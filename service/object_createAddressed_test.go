package service

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// newTestObjectServices returns an Object service wired to an Outbox2, both on example.com
func newTestObjectServices() (*Object, *Outbox2) {
	locator := Locator{host: "https://example.com"}
	outbox2 := Outbox2{locator: &locator, host: "https://example.com", inboxService: &Inbox{}}
	object := Object{host: "https://example.com", locatorService: &locator, outbox2Service: &outbox2}
	return &object, &outbox2
}

// newTestNoteActivity returns a Create activity for a note from userID, addressed to "to"
func newTestNoteActivity(userID primitive.ObjectID, to ...any) streams.Document {
	return streams.NewDocument(mapof.Any{
		vocab.PropertyType:  vocab.ActivityTypeCreate,
		vocab.PropertyID:    "urn:uuid:client-chosen-activity-id",
		vocab.PropertyActor: "https://example.com/@" + userID.Hex(),
		vocab.PropertyTo:    to,
		vocab.PropertyObject: map[string]any{
			vocab.PropertyType:    vocab.ObjectTypeNote,
			vocab.PropertyID:      "urn:uuid:client-chosen-object-id",
			vocab.PropertyContent: "@bob hello",
			vocab.PropertyTo:      to,
		},
	})
}

// TestObject_CreateAddressed confirms an addressed note is saved for its recipients only, with
// server-assigned ids, and put into the sender's outbox for delivery
func TestObject_CreateAddressed(t *testing.T) {

	objectService, _ := newTestObjectServices()
	session, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)

	userID := primitive.NewObjectID()
	activity := newTestNoteActivity(userID, "https://remote.example/@bob")

	objectURL, activityURL, err := objectService.CreateAddressed(session, userID, activity)
	require.NoError(t, err)

	require.True(t, strings.HasPrefix(objectURL, "https://example.com/@"+userID.Hex()+"/pub/objects/"), objectURL)
	require.Equal(t, objectURL, activity.Object().ID(), "the delivered activity carries the server's object id")
	require.Equal(t, activityURL, activity.ID(), "the delivered activity carries the server's activity id")

	// The Object is readable only by its recipients and its author
	object := model.NewObject()
	require.NoError(t, session.Collection("Object").Load(exp.Equal("userId", userID), &object))
	require.Equal(t, objectURL, object.Value[vocab.PropertyID])
	require.Equal(t, []string{"https://remote.example/@bob", "https://example.com/@" + userID.Hex()}, []string(object.Permissions))

	// The note leaves in the shape other servers read as a direct message
	note := streams.NewDocument(object.Value)
	require.Equal(t, []string{"https://remote.example/@bob"}, []string(note.To().IDs()))
	require.Equal(t, []string{"https://remote.example/@bob"}, slices.Collect(note.RangeMentions()))
	require.True(t, note.Get(vocab.PropertyDirectMessage).Bool())

	// The activity is in the sender's outbox, addressed to the same recipient
	item := model.NewOutboxItem()
	require.NoError(t, session.Collection("OutboxItem").Load(exp.Equal("actorId", userID), &item))
	require.Equal(t, activityURL, item.URL)
	require.True(t, item.Recipients.Contains("https://remote.example/@bob"))

	// The sender's own inbox has a copy, though the note does not name them
	inboxCount, err := session.Collection("Inbox").Count(exp.Equal("userId", userID))
	require.NoError(t, err)
	require.Equal(t, int64(1), inboxCount)
}

// TestObject_CreateAddressed_RefusesPublic confirms a public note is refused before anything is saved
func TestObject_CreateAddressed_RefusesPublic(t *testing.T) {

	objectService, _ := newTestObjectServices()
	session, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)

	userID := primitive.NewObjectID()
	activity := newTestNoteActivity(userID, vocab.NamespaceActivityStreamsPublic)

	_, _, err = objectService.CreateAddressed(session, userID, activity)
	require.Error(t, err)

	count, err := session.Collection("Object").Count(exp.All())
	require.NoError(t, err)
	require.Zero(t, count, "a refused public note must not leave an Object behind")
}

// TestObject_CreateAddressed_RefusesOtherActor confirms another actor's note is refused before anything is saved
func TestObject_CreateAddressed_RefusesOtherActor(t *testing.T) {

	objectService, _ := newTestObjectServices()
	session, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)

	activity := newTestNoteActivity(primitive.NewObjectID(), "https://remote.example/@bob")

	_, _, err = objectService.CreateAddressed(session, primitive.NewObjectID(), activity)
	require.Error(t, err)
	require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))

	count, err := session.Collection("Object").Count(exp.All())
	require.NoError(t, err)
	require.Zero(t, count, "a refused note must not leave an Object behind")
}

// TestOutbox2_PutUserActivity_RefusesOtherActor confirms a User cannot send as someone else
func TestOutbox2_PutUserActivity_RefusesOtherActor(t *testing.T) {

	_, outbox2 := newTestObjectServices()
	session, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)

	activity := newTestNoteActivity(primitive.NewObjectID(), "https://remote.example/@bob")

	_, err = outbox2.PutUserActivity(session, primitive.NewObjectID(), activity)
	require.Error(t, err)
	require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))

	count, err := session.Collection("OutboxItem").Count(exp.All())
	require.NoError(t, err)
	require.Zero(t, count)
}
