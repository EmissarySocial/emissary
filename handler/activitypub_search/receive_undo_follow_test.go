package activitypub_search

import (
	"context"
	"slices"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestInboxRouter_UnfollowNeedsAnUndo confirms that only an Undo reaches the unfollow handler, so an
// unsigned Delete that names a Follow cannot remove a saved search's follower its actor names
func TestInboxRouter_UnfollowNeedsAnUndo(t *testing.T) {

	const follower = "https://remote.example/users/bob"

	test := func(name string, activityType string, readsFollower bool) {
		t.Run(name, func(t *testing.T) {

			session := newRecordingSession(t)
			searchQuery := model.NewSearchQuery()
			routerContext := Context{factory: &service.Factory{}, session: session, searchQuery: &searchQuery}

			// The object's id answers 404, which is all that hannibal's DeletedObject asks of a Delete
			activity := streams.NewDocument(mapof.Any{
				vocab.PropertyType:  activityType,
				vocab.PropertyActor: follower,
				vocab.PropertyObject: mapof.Any{
					vocab.PropertyID:    "https://remote.example/missing",
					vocab.PropertyType:  vocab.ActivityTypeFollow,
					vocab.PropertyActor: follower,
				},
			})

			require.NoError(t, inboxRouter.Handle(routerContext, activity))
			require.Equal(t, readsFollower, slices.Contains(session.collections, "Follower"), "collections read: %v", session.collections)
		})
	}

	test("an Undo unfollows", vocab.ActivityTypeUndo, true)
	test("a Delete does not", vocab.ActivityTypeDelete, false)
}

/******************************************
 * recordingSession remembers every
 * collection it hands out
 ******************************************/

// recordingSession is a data.Session over an empty in-memory database that records each collection requested
type recordingSession struct {
	data.Session
	collections []string
}

// newRecordingSession returns a recordingSession over an empty in-memory database
func newRecordingSession(t *testing.T) *recordingSession {

	t.Helper()

	session, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)

	return &recordingSession{Session: session}
}

// Collection records the name, and returns that collection from the in-memory database
func (session *recordingSession) Collection(name string) data.Collection {
	session.collections = append(session.collections, name)
	return session.Session.Collection(name)
}
