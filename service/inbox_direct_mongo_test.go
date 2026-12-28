package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

const (
	testDirectHost = "https://example.com"
	testDirectBob  = "https://remote.social/users/bob"
	testDirectCara = "https://remote.social/users/cara"
	testDirectDan  = "https://other.social/users/dan"
)

// newTestDirectServices returns an Inbox, an Object, and a Collection service on example.com,
// wired together over one database on the local replica set
func newTestDirectServices(t *testing.T) (*Inbox, *Object, *Collection, data.Session) {

	t.Helper()

	_, session := newReplicaSetSession(t)

	locator := Locator{host: testDirectHost}
	items := CollectionItem{host: testDirectHost}
	collection := Collection{locatorService: &locator, collectionItemService: &items, host: testDirectHost}
	items.collectionService = &collection
	inbox := Inbox{host: testDirectHost}
	outbox2 := Outbox2{locator: &locator, host: testDirectHost, inboxService: &inbox}
	object := Object{host: testDirectHost, locatorService: &locator, outbox2Service: &outbox2, inboxService: &inbox, collectionService: &collection}

	return &inbox, &object, &collection, session
}

// testDirectNote describes one message delivered to a User's inbox
type testDirectNote struct {
	ID                   string
	Actor                string
	To                   []any
	CC                   []any
	Mentions             []string
	Context              string
	ConversationProperty string
	InReplyTo            string
}

// receive saves the note into the User's inbox, as the inbox handler does, and returns its row
func (note testDirectNote) receive(t *testing.T, inbox *Inbox, session data.Session, userID primitive.ObjectID) model.InboxActivity {

	t.Helper()

	tags := make([]any, 0, len(note.Mentions))

	for _, mention := range note.Mentions {
		tags = append(tags, mapof.Any{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyHref: mention})
	}

	object := mapof.Any{
		vocab.PropertyType:         vocab.ObjectTypeNote,
		vocab.PropertyID:           note.ID,
		vocab.PropertyAttributedTo: note.Actor,
		vocab.PropertyTo:           note.To,
		vocab.PropertyCC:           note.CC,
		vocab.PropertyTag:          tags,
	}

	if note.Context != "" {
		object[vocab.PropertyContext] = note.Context
	}

	if note.ConversationProperty != "" {
		object[vocab.PropertyConversation] = note.ConversationProperty
	}

	if note.InReplyTo != "" {
		object[vocab.PropertyInReplyTo] = note.InReplyTo
	}

	row := model.NewInboxActivity()
	row.UserID = userID
	row.ActorID = note.Actor
	row.ActivityID = note.ID + "/activity"
	row.ActivityType = vocab.ActivityTypeCreate
	row.ObjectType = vocab.ObjectTypeNote
	row.ObjectID = note.ID
	row.Context = note.Context
	row.PublishedDate = 1
	row.ReceivedDate = 1
	row.RawActivity = mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeCreate,
		vocab.PropertyID:     row.ActivityID,
		vocab.PropertyActor:  note.Actor,
		vocab.PropertyTo:     note.To,
		vocab.PropertyCC:     note.CC,
		vocab.PropertyObject: object,
	}

	require.NoError(t, inbox.Save(session, &row, "test"))
	return row
}

// countTestCollections returns the number of Collections in the test database
func countTestCollections(t *testing.T, session data.Session) int64 {

	t.Helper()

	count, err := session.Collection("Collection").Count(exp.All())
	require.NoError(t, err)
	return count
}

// TestInbox_DirectMessage_Mastodon confirms a Mastodon-style direct message is marked direct,
// and that receiving one creates no Collection, because the server keeps no roster
func TestInbox_DirectMessage_Mastodon(t *testing.T) {

	inbox, _, _, session := newTestDirectServices(t)
	userID := primitive.NewObjectID()
	me := testDirectHost + "/@" + userID.Hex()

	first := testDirectNote{ID: "https://remote.social/notes/1", Actor: testDirectBob, To: []any{me}, Mentions: []string{me}, Context: "https://remote.social/contexts/1"}.receive(t, inbox, session, userID)
	require.True(t, first.IsDirect)

	reply := testDirectNote{ID: "https://remote.social/notes/2", Actor: testDirectBob, To: []any{me}, Mentions: []string{me}, InReplyTo: "https://remote.social/notes/1"}.receive(t, inbox, session, userID)
	require.True(t, reply.IsDirect)

	require.Zero(t, countTestCollections(t, session))
}

// TestInbox_DirectMessage_FollowersOnly confirms a followers-only reply that mentions the User is
// a newsfeed post: it is stored, and is not direct
func TestInbox_DirectMessage_FollowersOnly(t *testing.T) {

	inbox, _, _, session := newTestDirectServices(t)
	userID := primitive.NewObjectID()
	me := testDirectHost + "/@" + userID.Hex()

	row := testDirectNote{
		ID:       "https://remote.social/notes/1",
		Actor:    testDirectBob,
		To:       []any{testDirectBob + "/followers"},
		CC:       []any{me},
		Mentions: []string{me},
	}.receive(t, inbox, session, userID)

	require.False(t, row.IsDirect)
}

// TestInbox_ContextOfMessage confirms the context key of a stored direct message is its
// `context`, or its `conversation` when it has none, and "" for a message the inbox does not have
func TestInbox_ContextOfMessage(t *testing.T) {

	inbox, _, _, session := newTestDirectServices(t)
	userID := primitive.NewObjectID()
	me := testDirectHost + "/@" + userID.Hex()

	testDirectNote{ID: "https://remote.social/notes/1", Actor: testDirectBob, To: []any{me}, Mentions: []string{me}, Context: "https://remote.social/contexts/1"}.receive(t, inbox, session, userID)
	testDirectNote{ID: "https://remote.social/notes/2", Actor: testDirectBob, To: []any{me}, Mentions: []string{me}, ConversationProperty: "tag:remote.social,2026:objectId=2:objectType=Conversation"}.receive(t, inbox, session, userID)
	testDirectNote{ID: "https://remote.social/notes/3", Actor: testDirectBob, To: []any{me}, Mentions: []string{me}}.receive(t, inbox, session, userID)

	require.Equal(t, "https://remote.social/contexts/1", inbox.ContextOfMessage(session, userID, "https://remote.social/notes/1"))
	require.Equal(t, "tag:remote.social,2026:objectId=2:objectType=Conversation", inbox.ContextOfMessage(session, userID, "https://remote.social/notes/2"))
	require.Empty(t, inbox.ContextOfMessage(session, userID, "https://remote.social/notes/3"))
	require.Empty(t, inbox.ContextOfMessage(session, userID, "https://remote.social/notes/4"))
	require.Empty(t, inbox.ContextOfMessage(session, userID, ""))

	// Another User's inbox does not answer for this one
	require.Empty(t, inbox.ContextOfMessage(session, primitive.NewObjectID(), "https://remote.social/notes/1"))
}

// TestInbox_DirectMessage_EditThatDropsTheUser confirms an Update of a direct message stays direct
// when its new addressing no longer names the User, as Mastodon sends it after a mention is removed
func TestInbox_DirectMessage_EditThatDropsTheUser(t *testing.T) {

	inbox, _, _, session := newTestDirectServices(t)
	userID := primitive.NewObjectID()
	me := testDirectHost + "/@" + userID.Hex()

	testDirectNote{ID: "https://remote.social/notes/1", Actor: testDirectBob, To: []any{me, testDirectCara}, Mentions: []string{me, testDirectCara}}.receive(t, inbox, session, userID)

	edit := streams.NewDocument(mapof.Any{
		vocab.PropertyType:  vocab.ActivityTypeUpdate,
		vocab.PropertyID:    "https://remote.social/notes/1/update",
		vocab.PropertyActor: testDirectBob,
		vocab.PropertyTo:    []any{testDirectCara},
		vocab.PropertyObject: mapof.Any{
			vocab.PropertyType:         vocab.ObjectTypeNote,
			vocab.PropertyID:           "https://remote.social/notes/1",
			vocab.PropertyAttributedTo: testDirectBob,
			vocab.PropertyTo:           []any{testDirectCara},
			vocab.PropertyTag:          []any{mapof.Any{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyHref: testDirectCara}},
		},
	})

	require.True(t, inbox.IsDirect(session, userID, edit))

	// The stored row is direct too
	row := model.NewInboxActivity()
	row.UserID = userID
	row.ActorID = testDirectBob
	row.ActivityID = edit.ID()
	row.ActivityType = vocab.ActivityTypeUpdate
	row.ObjectType = vocab.ObjectTypeNote
	row.ObjectID = "https://remote.social/notes/1"
	row.PublishedDate = 1
	row.ReceivedDate = 1
	row.RawActivity = edit.Map()

	require.NoError(t, inbox.Save(session, &row, "test"))
	require.True(t, row.IsDirect)

	// An Update of a post that is not a stored direct message is still judged by its addressing
	other := streams.NewDocument(mapof.Any{
		vocab.PropertyType:  vocab.ActivityTypeUpdate,
		vocab.PropertyActor: testDirectBob,
		vocab.PropertyTo:    []any{testDirectCara},
		vocab.PropertyObject: mapof.Any{
			vocab.PropertyType: vocab.ObjectTypeNote,
			vocab.PropertyID:   "https://remote.social/notes/2",
			vocab.PropertyTo:   []any{testDirectCara},
		},
	})

	require.False(t, inbox.IsDirect(session, userID, other))
}

// TestInbox_DirectMessage_TwoLocalUsers confirms two Users on this server keep one context key:
// the URL of the Collection that the starter's first message created
func TestInbox_DirectMessage_TwoLocalUsers(t *testing.T) {

	inbox, objectService, _, session := newTestDirectServices(t)
	aliceID := primitive.NewObjectID()
	benID := primitive.NewObjectID()
	alice := testDirectHost + "/@" + aliceID.Hex()
	ben := testDirectHost + "/@" + benID.Hex()

	// Alice starts the context
	activity := newTestNoteActivity(aliceID, ben)
	objectURL, _, err := objectService.CreateAddressed(session, aliceID, activity)
	require.NoError(t, err)

	contextKey := activity.Object().Context()
	require.NotEmpty(t, contextKey)
	require.EqualValues(t, 1, countTestCollections(t, session))

	// Ben receives it
	received := testDirectNote{ID: objectURL, Actor: alice, To: []any{ben}, Mentions: []string{ben}, Context: contextKey}.receive(t, inbox, session, benID)
	require.True(t, received.IsDirect)

	// Ben's reply, sent with no context as a Mastodon app sends it, leaves under Alice's key
	reply := newTestNoteActivity(benID, alice)
	reply.Object().Map()[vocab.PropertyInReplyTo] = objectURL

	_, _, err = objectService.CreateAddressed(session, benID, reply)
	require.NoError(t, err)
	require.Equal(t, contextKey, reply.Object().Context())

	// Ben has no Collection, because Alice's is the context
	require.EqualValues(t, 1, countTestCollections(t, session))
}

// TestObject_CreateAddressed_KeepsContext confirms a message that names a context leaves under
// that key, as `context` and as `conversation`, and that its Collection is not changed
func TestObject_CreateAddressed_KeepsContext(t *testing.T) {

	inbox, objectService, collection, session := newTestDirectServices(t)
	userID := primitive.NewObjectID()
	me := testDirectHost + "/@" + userID.Hex()

	// As outbox_CreateOrderedCollection stores it for the Conversations app
	created := model.NewCollection()
	created.UserID = userID
	created.CollectionType = model.CollectionTypeContext
	created.Read = []string{me}
	created.Write = []string{me}
	require.NoError(t, collection.Save(session, &created, "test"))

	contextKey := collection.ActivityPubURL(userID, created.CollectionID)

	activity := newTestNoteActivity(userID, testDirectBob)
	activity.Object().Map()[vocab.PropertyContext] = contextKey

	_, activityURL, err := objectService.CreateAddressed(session, userID, activity)
	require.NoError(t, err)
	require.Equal(t, contextKey, activity.Object().Context())
	require.Equal(t, contextKey, activity.Object().Get(vocab.PropertyConversation).String())
	require.Equal(t, contextKey, activity.Context())

	// The sender's own copy is a direct message
	sent := model.NewInboxActivity()
	require.NoError(t, inbox.LoadByActivityID(session, userID, activityURL, &sent))
	require.True(t, sent.IsDirect)

	// The Collection has no roster and lists no messages
	stored := model.NewCollection()
	require.NoError(t, collection.LoadByID(session, userID, created.CollectionID, &stored))
	require.Equal(t, []string{me}, []string(stored.Read))
	require.Equal(t, []string{me}, []string(stored.Write))
	require.Zero(t, stored.TotalItems)
	require.EqualValues(t, 1, countTestCollections(t, session))
}

// TestObject_CreateAddressed_ReplyContext confirms a reply sent without a context, as a Mastodon
// app sends it, leaves under the context key of the message it answers
func TestObject_CreateAddressed_ReplyContext(t *testing.T) {

	tests := []struct {
		name     string
		parent   testDirectNote
		expected string
	}{
		{name: "context", parent: testDirectNote{Context: "https://remote.social/contexts/1"}, expected: "https://remote.social/contexts/1"},
		{name: "conversation alone", parent: testDirectNote{ConversationProperty: "tag:remote.social,2026:objectId=1:objectType=Conversation"}, expected: "tag:remote.social,2026:objectId=1:objectType=Conversation"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {

			inbox, objectService, _, session := newTestDirectServices(t)
			userID := primitive.NewObjectID()
			me := testDirectHost + "/@" + userID.Hex()

			parent := test.parent
			parent.ID = "https://remote.social/notes/1"
			parent.Actor = testDirectBob
			parent.To = []any{me}
			parent.Mentions = []string{me}
			parent.receive(t, inbox, session, userID)

			activity := newTestNoteActivity(userID, testDirectBob)
			activity.Object().Map()[vocab.PropertyInReplyTo] = "https://remote.social/notes/1"

			_, _, err := objectService.CreateAddressed(session, userID, activity)
			require.NoError(t, err)

			require.Equal(t, test.expected, activity.Object().Context())
			require.Equal(t, test.expected, activity.Object().Get(vocab.PropertyConversation).String())
			require.Zero(t, countTestCollections(t, session), "a reply creates no Collection")
		})
	}
}

// TestObject_CreateAddressed_NewContext confirms a message that names no context and answers no
// known message creates a Collection of its User's, whose URL is its context key
func TestObject_CreateAddressed_NewContext(t *testing.T) {

	_, objectService, collection, session := newTestDirectServices(t)
	userID := primitive.NewObjectID()

	activity := newTestNoteActivity(userID, testDirectBob, testDirectCara)
	activity.Object().Map()[vocab.PropertyInReplyTo] = "https://remote.social/notes/unknown"

	_, _, err := objectService.CreateAddressed(session, userID, activity)
	require.NoError(t, err)

	contextKey := activity.Object().Context()
	require.Equal(t, contextKey, activity.Object().Get(vocab.PropertyConversation).String())

	created, err := collection.Query(session, exp.Equal("userId", userID))
	require.NoError(t, err)
	require.Len(t, created, 1)
	require.Equal(t, collection.ActivityPubURL(userID, created[0].CollectionID), contextKey)
	require.True(t, created[0].IsDirectContext())
	require.True(t, created[0].IsContext())

	// No one but its owner reads it, and it lists no messages
	require.False(t, created[0].IsReadable(testDirectBob))
	require.Zero(t, created[0].TotalItems)

	// A second new message is a second context
	again := newTestNoteActivity(userID, testDirectBob, testDirectCara)
	_, _, err = objectService.CreateAddressed(session, userID, again)
	require.NoError(t, err)
	require.NotEqual(t, contextKey, again.Object().Context())
}

// TestCollection_Save_DefaultType confirms a Collection saved with no type is stored as Custom,
// which is not a direct context, and that a type that is set is kept
func TestCollection_Save_DefaultType(t *testing.T) {

	_, _, collection, session := newTestDirectServices(t)
	userID := primitive.NewObjectID()

	untyped := model.NewCollection()
	untyped.UserID = userID
	require.NoError(t, collection.Save(session, &untyped, "test"))

	stored := model.NewCollection()
	require.NoError(t, collection.LoadByID(session, userID, untyped.CollectionID, &stored))
	require.Equal(t, model.CollectionTypeCustom, stored.CollectionType)
	require.False(t, stored.IsDirectContext())

	typed, err := collection.CreateContext(session, userID)
	require.NoError(t, err)

	require.NoError(t, collection.LoadByID(session, userID, typed.CollectionID, &stored))
	require.Equal(t, model.CollectionTypeContext, stored.CollectionType)
	require.True(t, stored.IsDirectContext())
}
