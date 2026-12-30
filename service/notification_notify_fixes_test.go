package service

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestNewNotification_UnloadableActorKeepsAddress keeps the actor's address when the actor cannot be loaded
func TestNewNotification_UnloadableActorKeepsAddress(t *testing.T) {

	const actorURL = "https://remote.example/users/ann"

	service := Notification{}
	user := testRecipient()
	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyID:     "https://remote.example/likes/1",
		vocab.PropertyType:   vocab.ActivityTypeLike,
		vocab.PropertyActor:  actorURL,
		vocab.PropertyObject: "https://local.example/notes/1",
	})

	notification := service.newNotification(user, model.NotificationTypeLike, activity)
	require.Equal(t, actorURL, notification.Actor.ProfileURL)
}

// TestIsDirectMessage_PublicObjectInPrivateWrapper never reads a public post as a direct message
func TestIsDirectMessage_PublicObjectInPrivateWrapper(t *testing.T) {

	user := testRecipient()

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType: vocab.ActivityTypeCreate,
		vocab.PropertyTo:   []any{user.ActivityPubURL()},
		vocab.PropertyObject: mapof.Any{
			vocab.PropertyType: vocab.ObjectTypeNote,
			vocab.PropertyTo:   []any{vocab.NamespaceActivityStreamsPublic},
		},
	})

	require.False(t, (&Notification{}).isDirectMessage(nil, activity, user))
}

// TestNotification_Notify_RefreshDoesNotPushAgain pushes a notification once, not again when it is refreshed
func TestNotification_Notify_RefreshDoesNotPushAgain(t *testing.T) {

	// A real session whose context carries a post-commit spool, so queued tasks can be read
	server := mongodb.NewServer(newDomainTestDatabase(t))
	tasks := postcommit.NewTasks()
	session, err := server.Session(postcommit.WithContext(context.Background(), tasks))
	require.NoError(t, err)
	t.Cleanup(session.Close)

	service := Notification{ruleService: &Rule{}, followingService: &Following{}}
	user := testRecipient()
	user.NotificationChannels = (&model.Notification{Type: model.NotificationTypeLike}).Channels()
	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyID:     "https://remote.example/likes/2",
		vocab.PropertyType:   vocab.ActivityTypeLike,
		vocab.PropertyActor:  "https://remote.example/users/ann",
		vocab.PropertyObject: "https://local.example/notes/2",
	})

	pushes := func() int {
		count := 0
		for _, task := range tasks.Drain() {
			if task.Name == "SendWebPushNotification" {
				count++
			}
		}
		return count
	}

	// The first delivery is new, so it is pushed
	first := service.newNotification(user, model.NotificationTypeLike, activity)
	require.NoError(t, service.notify(session, user, activity, &first))
	require.Equal(t, 1, pushes(), "a new notification is pushed")

	// The same activity again (an Update) refreshes the record without a second push
	second := service.newNotification(user, model.NotificationTypeLike, activity)
	require.NoError(t, service.notify(session, user, activity, &second))
	require.Equal(t, 0, pushes(), "a refresh must not push again")
}
