package mastodon

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// directMessagesTestConnection is the local MongoDB that these tests require
const directMessagesTestConnection = "mongodb://localhost:27017/?directConnection=true"

// newDirectMessagesTestSession opens a throwaway database, dropped when the test ends
func newDirectMessagesTestSession(t *testing.T) data.Session {

	t.Helper()
	mongotest.Require(t, directMessagesTestConnection)

	// Connect to the local server
	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(directMessagesTestConnection))
	require.NoError(t, err)

	// Use a database of its own, and clean it up afterward
	database := client.Database("emissary-test-" + primitive.NewObjectID().Hex())

	t.Cleanup(func() {
		require.NoError(t, database.Drop(context.Background()))
		require.NoError(t, client.Disconnect(context.Background()))
	})

	session, err := mongodb.NewServer(database).Session(context.Background())
	require.NoError(t, err)

	return session
}

// saveInboxMessage writes one direct activity about a message into a User's inbox
func saveInboxMessage(t *testing.T, session data.Session, userID primitive.ObjectID, activityType string, actor string, author string, url string, content string) {

	t.Helper()

	activity := model.NewInboxActivity()
	activity.UserID = userID
	activity.ActorID = actor
	activity.ActivityType = activityType
	activity.ObjectID = url
	activity.IsDirect = true
	activity.RawActivity = mapof.Any{
		vocab.PropertyType:  activityType,
		vocab.PropertyActor: actor,
		vocab.PropertyObject: mapof.Any{
			vocab.PropertyType:         vocab.ObjectTypeNote,
			vocab.PropertyID:           url,
			vocab.PropertyAttributedTo: author,
			vocab.PropertyContent:      content,
		},
	}

	require.NoError(t, session.Collection("Inbox").Save(&activity, "test"))
}

// TestDirectMessageDocument confirms who can read a direct message, and which copy of it is used
func TestDirectMessageDocument(t *testing.T) {

	const me = "https://local.example/@me"
	const ann = "https://remote.example/@ann"
	const mallory = "https://evil.example/@mallory"
	const mine = "https://local.example/@me/pub/objects/1"
	const theirs = "https://remote.example/notes/1"
	const deleted = "https://remote.example/notes/2"
	const forged = "https://remote.example/notes/3"

	session := newDirectMessagesTestSession(t)
	userID := primitive.NewObjectID()
	inbox := service.Inbox{}

	saveInboxMessage(t, session, userID, vocab.ActivityTypeCreate, me, me, mine, "hello")
	saveInboxMessage(t, session, userID, vocab.ActivityTypeCreate, ann, ann, theirs, "first")
	saveInboxMessage(t, session, userID, vocab.ActivityTypeUpdate, ann, ann, theirs, "edited")
	saveInboxMessage(t, session, userID, vocab.ActivityTypeCreate, ann, ann, deleted, "oops")
	saveInboxMessage(t, session, userID, vocab.ActivityTypeDelete, ann, ann, deleted, "")
	saveInboxMessage(t, session, userID, vocab.ActivityTypeCreate, mallory, ann, forged, "not from Ann")

	// The User's own message is found
	message, found := directMessageDocument(&inbox, session, nil, userID, mine)
	require.True(t, found)
	require.Equal(t, mine, message.ID())
	require.Equal(t, "hello", message.Content())

	// An edited message shows its latest text
	message, found = directMessageDocument(&inbox, session, nil, userID, theirs)
	require.True(t, found)
	require.Equal(t, "edited", message.Content())

	// Another User cannot read it
	_, found = directMessageDocument(&inbox, session, nil, primitive.NewObjectID(), mine)
	require.False(t, found)

	// Deleted, forged and unknown messages are not shown
	for _, url := range []string{deleted, forged, "https://remote.example/notes/404"} {
		_, found = directMessageDocument(&inbox, session, nil, userID, url)
		require.False(t, found, url)
	}
}

// TestDirectMessageDocument_FakeEditAndDelete confirms that only a message's author can change or remove it
func TestDirectMessageDocument_FakeEditAndDelete(t *testing.T) {

	const ann = "https://remote.example/@ann"
	const mallory = "https://evil.example/@mallory"
	const url = "https://remote.example/notes/1"

	session := newDirectMessagesTestSession(t)
	userID := primitive.NewObjectID()
	inbox := service.Inbox{}

	saveInboxMessage(t, session, userID, vocab.ActivityTypeCreate, ann, ann, url, "really Ann")
	saveInboxMessage(t, session, userID, vocab.ActivityTypeUpdate, mallory, ann, url, "fake edit")
	saveInboxMessage(t, session, userID, vocab.ActivityTypeUpdate, mallory, mallory, url, "stolen address")
	saveInboxMessage(t, session, userID, vocab.ActivityTypeDelete, mallory, mallory, url, "")

	// Ann's own words survive all three
	message, found := directMessageDocument(&inbox, session, nil, userID, url)
	require.True(t, found)
	require.Equal(t, "really Ann", message.Content())
}
