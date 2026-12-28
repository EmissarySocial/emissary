package service

import (
	"slices"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestObject_ErrorsCarryNoValue verifies that every error Object writes names the Object by its
// id, and never carries its value, which is a User's addressed post
func TestObject_ErrorsCarryNoValue(t *testing.T) {

	// O13: these errors attached the whole Object, value included, and the mongo reporter
	// stores every detail in ErrorLog
	service := Object{host: "https://example.com", locatorService: &Locator{host: "https://example.com"}}
	session := brokenSession{}
	userID := primitive.NewObjectID()

	// requireNoValue checks one error for the post's content and its recipient
	requireNoValue := func(t *testing.T, err error) {
		t.Helper()
		require.Error(t, err)
		secretcheck.RequireAbsent(t, err, "the private message body")
		secretcheck.RequireAbsent(t, err, "private-recipient")
	}

	// newObject returns an addressed post
	newObject := func() model.Object {
		object := model.NewObject()
		object.UserID = userID
		object.Value = mapof.Any{
			vocab.PropertyType:    vocab.ObjectTypeNote,
			vocab.PropertyContent: "the private message body",
			vocab.PropertyTo:      []string{"https://example.com/@private-recipient"},
		}
		return object
	}

	t.Run("a failed save", func(t *testing.T) {
		object := newObject()
		requireNoValue(t, service.Save(session, &object, "test"))
	})

	t.Run("a failed delete", func(t *testing.T) {
		object := newObject()
		requireNoValue(t, service.Delete(session, &object, "test"))
	})

	t.Run("a failed save while creating", func(t *testing.T) {

		activity := streams.NewDocument(mapof.Any{
			vocab.PropertyType:  vocab.ActivityTypeCreate,
			vocab.PropertyActor: "https://example.com/@" + userID.Hex(),
			vocab.PropertyTo:    []string{"https://example.com/@private-recipient"},
			vocab.PropertyObject: mapof.Any{
				vocab.PropertyType:    vocab.ObjectTypeNote,
				vocab.PropertyContent: "the private message body",
				vocab.PropertyTo:      []string{"https://example.com/@private-recipient"},
			},
		})

		_, _, err := service.CreateAddressed(session, userID, activity)
		requireNoValue(t, err)
	})
}

/******************************************
 * Pinning tests for the rest of object.go
 ******************************************/

// TestObject_Lifecycle pins that Refresh links the service to its factory, and that Close changes nothing
func TestObject_Lifecycle(t *testing.T) {

	factory := &Factory{serverFactory: &lifecycleServerFactory{}, port: ":8080"}
	factory.config.Hostname = "example.com"

	service := NewObject()
	require.Equal(t, Object{}, service)

	service.Refresh(factory)
	require.Equal(t, "https://example.com:8080", service.host)
	require.Same(t, factory.Locator(), service.locatorService)
	require.Same(t, factory.Outbox2(), service.outbox2Service)
	require.Nil(t, service.queue)

	before := service
	service.Close()
	require.Equal(t, before, service)
}

// svcbStoreObject saves and returns an Object for the User, readable by the named actors
func svcbStoreObject(t *testing.T, service *Object, session data.Session, userID primitive.ObjectID, permissions ...string) model.Object {

	t.Helper()

	object := model.NewObject()
	object.UserID = userID
	object.Permissions = permissions
	object.Value = mapof.Any{vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyContent: "hello"}

	require.NoError(t, service.Save(session, &object, "test"))
	return object
}

// TestObject_Save_AssignsIDs pins that Save writes the Object's own URL and its author into the value, replacing what was there
func TestObject_Save_AssignsIDs(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := Object{host: "https://example.com"}
	userID := primitive.NewObjectID()

	object := model.NewObject()
	object.UserID = userID
	object.Value = mapof.Any{vocab.PropertyID: "urn:uuid:chosen-by-the-client", vocab.PropertyAttributedTo: "https://evil.example/@mallory"}
	require.NoError(t, service.Save(session, &object, "test"))

	loaded := model.NewObject()
	require.NoError(t, service.LoadByID(session, userID, object.ObjectID, &loaded))
	require.Equal(t, "https://example.com/@"+userID.Hex()+"/pub/objects/"+object.ObjectID.Hex(), loaded.Value.GetString(vocab.PropertyID))
	require.Equal(t, "https://example.com/@"+userID.Hex(), loaded.Value.GetString(vocab.PropertyAttributedTo))
	require.Equal(t, service.ActivityPubURL(userID, object.ObjectID), loaded.Value.GetString(vocab.PropertyID))
}

// TestObject_Save_NilValue stamps an Object whose value map is nil, instead of panicking
func TestObject_Save_NilValue(t *testing.T) {

	service := Object{host: "https://example.com"}
	object := model.NewObject()
	object.UserID = primitive.NewObjectID()
	object.Value = nil

	// brokenSession fails the write itself, after the value has been stamped
	require.NotPanics(t, func() {
		require.Error(t, service.Save(brokenSession{}, &object, "test"))
	})

	require.Equal(t, "https://example.com/@"+object.UserID.Hex(), object.Value.GetString(vocab.PropertyAttributedTo))
	require.Equal(t, "https://example.com/@"+object.UserID.Hex()+"/pub/objects/"+object.ObjectID.Hex(), object.Value.GetString(vocab.PropertyID))
}

// TestObject_Queries pins the reads: each is scoped to its User, and none returns a deleted Object
func TestObject_Queries(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := Object{host: "https://example.com"}

	alice := primitive.NewObjectID()
	bob := primitive.NewObjectID()

	first := svcbStoreObject(t, &service, session, alice)
	second := svcbStoreObject(t, &service, session, alice)
	other := svcbStoreObject(t, &service, session, bob)
	deleted := svcbStoreObject(t, &service, session, alice)
	require.NoError(t, service.Delete(session, &deleted, "test"))

	// rangeIDs collects the IDs that a range yields
	rangeIDs := func(t *testing.T, criteria exp.Expression, options ...option.Option) []string {
		t.Helper()
		objects, err := service.Range(session, criteria, options...)
		require.NoError(t, err)
		result := make([]string, 0)
		for object := range objects {
			result = append(result, object.ID())
		}
		return result
	}

	t.Run("Count leaves out deleted Objects", func(t *testing.T) {
		count, err := service.Count(session, exp.All())
		require.NoError(t, err)
		require.Equal(t, int64(3), count)

		count, err = service.Count(session, exp.Equal("userId", bob))
		require.NoError(t, err)
		require.Equal(t, int64(1), count)

		count, err = service.Count(session, exp.Equal("userId", primitive.NewObjectID()))
		require.NoError(t, err)
		require.Zero(t, count)
	})

	t.Run("Range honors its options", func(t *testing.T) {
		require.Equal(t, []string{first.ID(), second.ID(), other.ID()}, rangeIDs(t, exp.All(), option.SortAsc("_id")))
		require.Equal(t, []string{other.ID()}, rangeIDs(t, exp.All(), option.SortDesc("_id"), option.MaxRows(1)))
	})

	t.Run("RangeByUser yields only that User's live Objects", func(t *testing.T) {
		objects, err := service.RangeByUser(session, alice, option.SortAsc("_id"))
		require.NoError(t, err)

		ids := make([]string, 0)
		for object := range objects {
			require.Equal(t, alice, object.UserID)
			ids = append(ids, object.ID())
		}

		require.Equal(t, []string{first.ID(), second.ID()}, ids)
	})

	t.Run("RangeByUser yields nothing for a User with no Objects", func(t *testing.T) {
		objects, err := service.RangeByUser(session, primitive.NilObjectID)
		require.NoError(t, err)
		require.Empty(t, slices.Collect(objects))
	})

	t.Run("LoadByID finds the User's own Object", func(t *testing.T) {
		loaded := model.NewObject()
		require.NoError(t, service.LoadByID(session, alice, first.ObjectID, &loaded))
		require.Equal(t, first.ObjectID, loaded.ObjectID)
		require.Equal(t, "hello", loaded.Value.GetString(vocab.PropertyContent))
	})

	t.Run("LoadByID refuses another User's Object", func(t *testing.T) {
		loaded := model.NewObject()
		require.True(t, derp.IsNotFound(service.LoadByID(session, bob, first.ObjectID, &loaded)))
	})

	t.Run("LoadByID refuses a deleted Object", func(t *testing.T) {
		loaded := model.NewObject()
		require.True(t, derp.IsNotFound(service.LoadByID(session, alice, deleted.ObjectID, &loaded)))
	})

	t.Run("LoadByToken reads the token as a hex ObjectID", func(t *testing.T) {
		loaded := model.NewObject()
		require.NoError(t, service.LoadByToken(session, alice, second.ObjectID.Hex(), &loaded))
		require.Equal(t, second.ObjectID, loaded.ObjectID)
	})

	t.Run("LoadByToken accepts upper case hex", func(t *testing.T) {
		loaded := model.NewObject()
		require.NoError(t, service.LoadByToken(session, alice, strings.ToUpper(second.ObjectID.Hex()), &loaded))
		require.Equal(t, second.ObjectID, loaded.ObjectID)
	})

	// checkBadToken confirms that a token that is not an ObjectID answers NotFound without a query
	checkBadToken := func(name string, token string) {
		t.Helper()
		t.Run("LoadByToken answers NotFound for "+name, func(t *testing.T) {
			loaded := model.NewObject()
			err := service.LoadByToken(svcbFailing(session, "Object.Load"), alice, token, &loaded)
			require.True(t, derp.IsNotFound(err), "%v", err)
			require.False(t, svcbIsFault(err))
		})
	}

	checkBadToken("an empty token", "")
	checkBadToken("a short token", "abc123")
	checkBadToken("a token that is not hex", "zzzzzzzzzzzzzzzzzzzzzzzz")
	checkBadToken("a token that is too long", second.ObjectID.Hex()+"00")
	checkBadToken("a token with surrounding space", " "+second.ObjectID.Hex())
	checkBadToken("a token that is not UTF-8", "\xff\xfe")

	t.Run("Delete hides the Object from every read", func(t *testing.T) {
		loaded := model.NewObject()
		require.NoError(t, service.Load(session, exp.Equal("_id", other.ObjectID), &loaded))
		require.NoError(t, service.Delete(session, &loaded, "test"))
		require.True(t, derp.IsNotFound(service.Load(session, exp.Equal("_id", other.ObjectID), &loaded)))
	})
}

// TestObject_DatabaseErrors pins that each read wraps the error its collection returns
func TestObject_DatabaseErrors(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := Object{host: "https://example.com"}
	userID := primitive.NewObjectID()

	t.Run("Count", func(t *testing.T) {
		_, err := service.Count(svcbFailing(session, "Object.Count"), exp.All())
		svcbRequireFault(t, err)
	})

	t.Run("Range", func(t *testing.T) {
		objects, err := service.Range(svcbFailing(session, "Object.Iterator"), exp.All())
		svcbRequireFault(t, err)
		require.Nil(t, objects)
	})

	t.Run("RangeByUser", func(t *testing.T) {
		objects, err := service.RangeByUser(svcbFailing(session, "Object.Iterator"), userID)
		svcbRequireFault(t, err)
		require.Nil(t, objects)
	})

	t.Run("Load", func(t *testing.T) {
		object := model.NewObject()
		svcbRequireFault(t, service.Load(svcbFailing(session, "Object.Load"), exp.All(), &object))
	})

	t.Run("LoadByToken", func(t *testing.T) {
		object := model.NewObject()
		svcbRequireFault(t, service.LoadByToken(svcbFailing(session, "Object.Load"), userID, primitive.NewObjectID().Hex(), &object))
	})
}

// TestObject_ActivityPubURL pins the URL an Object is served at
func TestObject_ActivityPubURL(t *testing.T) {

	userID := primitive.NewObjectID()
	objectID := primitive.NewObjectID()

	service := Object{host: "https://example.com"}
	require.Equal(t, "https://example.com/@"+userID.Hex()+"/pub/objects/"+objectID.Hex(), service.ActivityPubURL(userID, objectID))

	// A service with no host, and zero IDs, still builds a URL
	require.Equal(t, "/@000000000000000000000000/pub/objects/000000000000000000000000", (&Object{}).ActivityPubURL(primitive.NilObjectID, primitive.NilObjectID))
}

// TestObject_IsAllowed pins who may read an Object: anyone when it names Public, otherwise only the actors it names
func TestObject_IsAllowed(t *testing.T) {

	service := &Object{}

	// check compares IsAllowed, and its opposite, for one Object and actor
	check := func(name string, permissions []string, actorID string, expected bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			object := model.Object{Permissions: permissions}
			require.Equal(t, expected, service.IsAllowed(&object, actorID))
			require.Equal(t, !expected, service.NotAllowed(&object, actorID))
		})
	}

	check("no permissions allow no one", nil, "https://example.com/@alice", false)
	check("no permissions refuse an anonymous reader", nil, "", false)
	check("an empty list refuses an anonymous reader", []string{}, "", false)
	check("a named actor may read", []string{"https://example.com/@alice"}, "https://example.com/@alice", true)
	check("another actor may not", []string{"https://example.com/@alice"}, "https://example.com/@bob", false)
	check("an anonymous reader may not read an addressed Object", []string{"https://example.com/@alice"}, "", false)
	check("an empty permission does not admit an anonymous reader", []string{""}, "", false)
	check("actors are matched by case", []string{"https://example.com/@Alice"}, "https://example.com/@alice", false)
	check("a trailing slash is a different actor", []string{"https://example.com/@alice/"}, "https://example.com/@alice", false)
	check("the full Public IRI admits anyone", []string{vocab.NamespaceActivityStreamsPublic}, "", true)
	check("as:Public admits anyone", []string{vocab.NamespaceASPublic}, "https://example.com/@bob", true)
	check("bare Public admits anyone", []string{vocab.NamespacePublic}, "", true)
	check("Public among other recipients admits anyone", []string{"https://example.com/@alice", vocab.NamespaceActivityStreamsPublic}, "https://example.com/@bob", true)
	check("lower case public is not Public", []string{"public"}, "", false)
}

// TestObject_CreateAddressed_OtherActor pins that an activity from another actor fails after its Object was saved
func TestObject_CreateAddressed_OtherActor(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	objectService, _ := newTestObjectServices()
	userID := primitive.NewObjectID()

	activity := newTestNoteActivity(primitive.NewObjectID(), "https://example.org/@bob")

	objectURL, activityURL, err := objectService.CreateAddressed(session, userID, activity)
	require.Error(t, err)
	require.Empty(t, objectURL)
	require.Empty(t, activityURL)

	// The Object is saved before the outbox refuses the activity.  Outside a transaction it stays.
	count, err := objectService.Count(session, exp.Equal("userId", userID))
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
}

// TestObject_CreateAddressed_Types pins that only a Note tells the sender's other apps about a new direct message
func TestObject_CreateAddressed_Types(t *testing.T) {

	// check creates one addressed object of the given type, and returns the realtime tasks it queued
	check := func(name string, objectType string, expectedTasks int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			_, session, tasks := svcbNewSession(t)
			objectService, _ := newTestObjectServices()
			userID := primitive.NewObjectID()

			activity := newTestNoteActivity(userID, "https://example.org/@bob")
			object := activity.Object().Map()
			object[vocab.PropertyType] = objectType
			object[vocab.PropertyContext] = "https://example.org/contexts/1"
			activity.SetProperty(vocab.PropertyObject, object)

			objectURL, _, err := objectService.CreateAddressed(session, userID, activity)
			require.NoError(t, err)

			nudges := make([]mapof.Any, 0)
			for _, task := range tasks.Drain() {
				if task.Name == "PublishRealtimeMessage" {
					nudges = append(nudges, task.Arguments)
				}
			}

			require.Len(t, nudges, expectedTasks)

			// The stored Object keeps the context and the recipients of the object it was made from
			objects, err := objectService.RangeByUser(session, userID)
			require.NoError(t, err)
			stored := slices.Collect(objects)
			require.Len(t, stored, 1)
			require.Equal(t, "https://example.org/contexts/1", stored[0].Context)
			require.Equal(t, []string{"https://example.org/@bob"}, []string(stored[0].Permissions))
			require.Equal(t, objectURL, stored[0].Value.GetString(vocab.PropertyID))

			if expectedTasks == 1 {
				require.Equal(t, mapof.Any{
					"hostname": "example.com",
					"objectId": userID.Hex(),
					"recordId": stored[0].ObjectID.Hex(),
					"topic":    realtime.TopicDirectMessageSent,
				}, nudges[0])
			}
		})
	}

	check("a Note is announced", vocab.ObjectTypeNote, 1)
	check("an Article is not", vocab.ObjectTypeArticle, 0)
	check("an object with no type is not", "", 0)
}

// FuzzObject_LoadByToken checks that any token either names an ObjectID or answers NotFound, and never panics
func FuzzObject_LoadByToken(f *testing.F) {

	f.Add("")
	f.Add("abc123")
	f.Add("zzzzzzzzzzzzzzzzzzzzzzzz")
	f.Add("5f43a1b2c3d4e5f6a7b8c9d0")
	f.Add("5F43A1B2C3D4E5F6A7B8C9D0")
	f.Add("\xff\xfe")

	service := &Object{}

	f.Fuzz(func(t *testing.T, token string) {

		object := model.NewObject()
		err := service.LoadByToken(brokenSession{}, primitive.NilObjectID, token, &object)

		// The broken session finds nothing, so every token ends in NotFound
		require.True(t, derp.IsNotFound(err), "%v", err)
	})
}

// FuzzObject_IsAllowed checks that an Object readable by one named actor admits that actor and no other
func FuzzObject_IsAllowed(f *testing.F) {

	f.Add("https://example.com/@alice", "https://example.com/@alice")
	f.Add("https://example.com/@alice", "")
	f.Add("", "")
	f.Add("Public", "anyone")
	f.Add("\xff", "\xff")

	service := &Object{}

	f.Fuzz(func(t *testing.T, permission string, actorID string) {

		object := model.Object{Permissions: []string{permission}}
		allowed := service.IsAllowed(&object, actorID)

		require.Equal(t, !allowed, service.NotAllowed(&object, actorID))

		isPublic := (permission == vocab.NamespacePublic) || (permission == vocab.NamespaceASPublic) || (permission == vocab.NamespaceActivityStreamsPublic)
		isNamed := (actorID != "") && (permission == actorID)
		require.Equal(t, isPublic || isNamed, allowed)
	})
}
