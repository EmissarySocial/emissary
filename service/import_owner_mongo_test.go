package service

import (
	"encoding/json"
	"maps"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests run every importer against a real MongoDB, and read back the rows it wrote.
// They skip when no database is reachable.

// importOwnerCase is one importer, and a document that it accepts from another server
type importOwnerCase struct {
	importer   Importable
	collection string      // Collection that receives the record
	document   mapof.Any   // Exported record, with no owner
	ownerKey   string      // Property of the document that names the owner
	expected   primitive.M // Fields that tie the saved record to the importing User
}

// importOwnerTest holds every importer that the Stream and Collection tests do not cover
type importOwnerTest struct {
	pipelineTest
	user  model.User
	cases map[string]importOwnerCase
}

// newImportOwnerTest wires every importer to one database, and to one User with an Import in progress
func newImportOwnerTest(t *testing.T) importOwnerTest {

	const host = "https://example.com"

	t.Helper()
	captureReports(t)

	test := newPipelineTest(t, host)
	test.service.importedObjects = importedObjects{}

	user := model.NewUser()
	require.NoError(t, test.session.Collection("User").Load(exp.Equal("_id", test.userID), &user))

	// The item that is being imported has no RemoteID yet, exactly as Import creates it
	waiting := model.NewImportItem()
	waiting.UserID = user.UserID
	waiting.ImportID = primitive.NewObjectID()
	waiting.StateID = model.ImportItemStateNew
	require.NoError(t, test.session.Collection("ImportItem").Save(&waiting, "test"))

	// A Following needs a Folder, and an Annotation needs its document
	inbox := newTestFolder(user.UserID, "Inbox", 1)
	require.NoError(t, test.session.Collection("Folder").Save(&inbox, "test"))
	test.cache(t, mapof.Any{"id": "https://remote.example/note", "type": vocab.ObjectTypeNote, "content": "Hello"})

	importItems := &ImportItem{}
	folders, newsFeed := NewFolder(), NewNewsFeed()
	users := &User{activityService: test.service.activityService, keyService: test.service.keyService, host: host}
	folders.importItemService, folders.newsFeedService = importItems, &newsFeed
	newsFeed.importItemService, newsFeed.folderService = importItems, &folders

	circles, identities, privileges := &Circle{}, &Identity{}, &Privilege{}
	circles.importItemService, circles.privilegeService = importItems, privileges
	identities.activityService, identities.privilegeService = test.service.activityService, privileges
	privileges.circleService, privileges.identityService, privileges.importItemService = circles, identities, importItems

	rules := NewRule()
	rules.importItemService, rules.userService = importItems, users

	following := NewFollowing()
	following.folderService, following.importItemService, following.newsFeedService = &folders, importItems, &newsFeed
	following.ruleService, following.userService = &rules, users
	following.sseUpdateChannel = make(chan realtime.Message, 8)

	outbox := &Outbox{importItemService: importItems, userService: users}
	rules.outboxService = outbox

	ownedByUser := primitive.M{"userId": user.UserID}
	outboxOwner := primitive.M{"actorType": model.ActorTypeUser, "actorId": user.UserID}
	remoteActivity := mapof.Any{"type": vocab.ActivityTypeCreate, "actor": "https://old.example/@bob", "object": "https://old.example/1"}

	cases := map[string]importOwnerCase{
		"Rule": {
			importer:   &rules,
			collection: "Rule",
			document:   mapof.Any{"ruleId": newHexID(), "type": model.RuleTypeDomain, "action": model.RuleActionBlock, "trigger": "innocent.example"},
			ownerKey:   "userId",
			expected:   ownedByUser,
		},
		"Circle": {
			importer:   circles,
			collection: "Circle",
			document:   mapof.Any{"circleId": newHexID(), "name": "Friends", "icon": "circle"},
			ownerKey:   "userId",
			expected:   ownedByUser,
		},
		"Annotation": {
			importer:   &Annotation{activityService: test.service.activityService, importItemService: importItems},
			collection: "Annotation",
			document:   mapof.Any{"annotationId": newHexID(), "url": "https://remote.example/note", "content": "My note"},
			ownerKey:   "userId",
			expected:   ownedByUser,
		},
		"Folder": {
			importer:   &folders,
			collection: "Folder",
			document:   mapof.Any{"folderId": newHexID(), "label": "Imported"},
			ownerKey:   "userId",
			expected:   ownedByUser,
		},
		"Following": {
			importer:   &following,
			collection: "Following",
			document:   mapof.Any{"followingId": newHexID(), "label": "Alice", "url": "https://remote.example/@alice"},
			ownerKey:   "userId",
			expected:   ownedByUser,
		},
		"Follower": {
			importer:   &Follower{userService: users},
			collection: "Follower",
			document:   mapof.Any{"followerId": newHexID(), "type": model.FollowerTypeStream, "method": model.FollowerMethodActivityPub, "actor": mapof.Any{"profileUrl": "https://remote.example/@alice"}},
			ownerKey:   "parentId",
			expected:   primitive.M{"type": model.FollowerTypeUser, "parentId": user.UserID, "stateId": model.FollowerStateImportPending},
		},
		"NewsItem": {
			importer:   &newsFeed,
			collection: "NewsFeed",
			document:   mapof.Any{"newsItemId": newHexID(), "url": "https://remote.example/note"},
			ownerKey:   "userId",
			expected:   ownedByUser,
		},
		"Privilege": {
			importer:   privileges,
			collection: "Privilege",
			document:   mapof.Any{"privilegeId": newHexID(), "name": "Member", "identifierType": model.IdentifierTypeEmail, "identifierValue": "carol@remote.example"},
			ownerKey:   "userId",
			expected:   ownedByUser,
		},
		"Product": {
			importer:   &Product{importItemService: importItems},
			collection: "Product",
			document:   mapof.Any{"productId": newHexID(), "name": "Monthly"},
			ownerKey:   "userId",
			expected:   ownedByUser,
		},
		"Response": {
			importer:   &Response{importItemService: importItems, newsFeedService: &newsFeed},
			collection: "Response",
			document:   mapof.Any{"responseId": newHexID(), "actor": host + "/@somebody-else", "object": "https://remote.example/note", "type": vocab.ActivityTypeLike},
			ownerKey:   "userId",
			expected:   primitive.M{"userId": user.UserID, "actor": user.ActivityPubURL()},
		},
		"MerchantAccount": {
			importer:   &MerchantAccount{importItemService: importItems, encryptionKey: ed25519TestMasterKey},
			collection: "MerchantAccount",
			document:   mapof.Any{"MerchantAccountID": newHexID(), "Type": model.ConnectionProviderStripeConnect, "Name": "Shop"},
			ownerKey:   "UserID",
			expected:   primitive.M{"userId": user.UserID, "stateId": model.MerchantAccountStatePending},
		},
		"Outbox": {
			importer:   outbox,
			collection: "Outbox",
			document:   mapof.Any{"outboxMessageId": newHexID(), "actorType": model.ActorTypeApplication, "activityType": vocab.ActivityTypeCreate},
			ownerKey:   "actorId",
			expected:   primitive.M{"actorType": model.ActorTypeUser, "actorId": user.UserID, "actorUrl": user.ActivityPubURL()},
		},
		"Outbox2": {
			importer:   test.service,
			collection: "OutboxItem",
			document:   mapof.Any{"activityId": newHexID(), "actorType": model.ActorTypeUser, "activity": remoteActivity},
			ownerKey:   "actorId",
			expected:   outboxOwner,
		},
		"Outbox2 legacy": {
			importer:   test.service.LegacyImporter(),
			collection: "OutboxItem",
			document:   mapof.Any{"outboxMessageId": newHexID(), "actorType": model.ActorTypeUser, "activityType": vocab.ActivityTypeCreate, "objectId": "https://old.example/1"},
			ownerKey:   "actorId",
			expected:   outboxOwner,
		},
	}

	return importOwnerTest{pipelineTest: test, user: user, cases: cases}
}

// newHexID returns a new record ID, as an exported document writes it
func newHexID() string {
	return primitive.NewObjectID().Hex()
}

// importRecord imports the document, and returns the one row that the importer saved
func (test importOwnerTest) importRecord(t *testing.T, importCase importOwnerCase, document mapof.Any) primitive.M {

	t.Helper()

	body, err := json.Marshal(document)
	require.NoError(t, err)

	record := model.NewImport()
	item := model.NewImportItem()
	item.UserID = test.user.UserID

	// The legacy Outbox starts a background fetch after it saves, so its rows are caught on the way in
	if importCase.collection == "Outbox" {
		session := &refusingSession{Session: test.session, refuse: importCase.collection}
		require.Error(t, importCase.importer.Import(session, &record, &item, &test.user, body))
		require.NotNil(t, session.refused, "the importer tried to save its record")
		return toBSON(t, session.refused)
	}

	require.NoError(t, importCase.importer.Import(test.session, &record, &item, &test.user, body))

	rows := make([]primitive.M, 0)
	require.NoError(t, test.session.Collection(importCase.collection).Query(&rows, exp.Equal("_id", item.LocalID)))
	require.Len(t, rows, 1)
	return rows[0]
}

// TestImport_OwnerIsImportingUser confirms that each importer gives its record to the importing
// User, both when the document names no owner and when it names another User
func TestImport_OwnerIsImportingUser(t *testing.T) {

	check := func(name string, setOwner func(document mapof.Any, key string)) {
		t.Run(name, func(t *testing.T) {

			test := newImportOwnerTest(t)

			for name, importCase := range test.cases {
				t.Run(name, func(t *testing.T) {

					document := maps.Clone(importCase.document)
					setOwner(document, importCase.ownerKey)
					row := test.importRecord(t, importCase, document)

					for key, expected := range importCase.expected {
						require.EqualValues(t, expected, row[key], key)
					}
				})
			}
		})
	}

	check("no owner", func(mapof.Any, string) {})

	check("another User", func(document mapof.Any, key string) {
		document[key] = newHexID()
	})
}

// TestRule_Import_AppliesToImporterOnly confirms that an imported Rule is not published, judges nothing
// for another User or the domain, and leaves the domain's own Rule for the same trigger alone
func TestRule_Import_AppliesToImporterOnly(t *testing.T) {

	test := newImportOwnerTest(t)
	importCase := test.cases["Rule"]
	rules := importCase.importer.(*Rule)

	domainRule := model.NewRule()
	domainRule.Type = model.RuleTypeDomain
	domainRule.Action = model.RuleActionLabel
	domainRule.Label = "Careful"
	domainRule.Trigger = "innocent.example"
	domainRule.MatchKey = model.RuleMatchKey(domainRule.Type, domainRule.Trigger)
	require.NoError(t, test.session.Collection("Rule").Save(&domainRule, "test"))

	// The document claims to be the domain's published Rule, and to match a different key
	document := maps.Clone(importCase.document)
	document["ruleId"] = domainRule.RuleID.Hex()
	document["matchKey"] = "DOMAIN:somebody.example"
	document["isPublic"] = true
	document["publishDate"] = 1
	row := test.importRecord(t, importCase, document)
	require.Equal(t, domainRule.MatchKey, row["matchKey"])
	require.Zero(t, row["publishDate"])

	keys := []string{domainRule.MatchKey, "DOMAIN:somebody.example"}

	check := func(userID primitive.ObjectID, expected ...string) {

		found, err := rules.QueryByMatchKeys(test.session, userID, keys)
		require.NoError(t, err)

		actions := make([]string, 0, len(found))
		for _, rule := range found {
			actions = append(actions, rule.Action)
		}

		require.ElementsMatch(t, expected, actions)
	}

	check(primitive.NilObjectID, model.RuleActionLabel)
	check(primitive.NewObjectID(), model.RuleActionLabel)
	check(test.user.UserID, model.RuleActionLabel, model.RuleActionBlock)
}

/******************************************
 * Refusing Session
 ******************************************/

// refusingSession is a data.Session that refuses every save to one collection, and keeps the last record
type refusingSession struct {
	data.Session
	refuse  string
	refused data.Object
}

// Collection returns the named collection, which refuses saves when it is the one being watched
func (session *refusingSession) Collection(name string) data.Collection {

	collection := session.Session.Collection(name)

	if name != session.refuse {
		return collection
	}

	return refusingCollection{Collection: collection, session: session}
}

// refusingCollection is the data.Collection that a refusingSession watches
type refusingCollection struct {
	data.Collection
	session *refusingSession
}

// Save keeps the record, and returns an error
func (collection refusingCollection) Save(object data.Object, _ string) error {
	collection.session.refused = object
	return derp.Internal("service.refusingCollection.Save", "Refused by the test")
}

// toBSON returns a record in the form that the database would store it
func toBSON(t *testing.T, object data.Object) primitive.M {

	t.Helper()

	body, err := bson.Marshal(object)
	require.NoError(t, err)

	result := primitive.M{}
	require.NoError(t, bson.Unmarshal(body, &result))
	return result
}
