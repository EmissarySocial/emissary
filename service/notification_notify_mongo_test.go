package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestNotification_NotifyFromActivity_UnfollowNeedsAnUndo pins that only an Undo removes a FOLLOW
// notification, so an unsigned Delete that names a Follow leaves it in place
func TestNotification_NotifyFromActivity_UnfollowNeedsAnUndo(t *testing.T) {

	const follower = "https://remote.example/users/bob"

	test := func(activityType string, wantRemoved bool) {
		t.Run(activityType, func(t *testing.T) {

			_, session := newReplicaSetSession(t)
			service := Notification{}
			user := model.NewUser()
			notification := saveFollowNotification(t, session, user.UserID, follower)

			activity := streams.NewDocument(mapof.Any{
				vocab.PropertyType:  activityType,
				vocab.PropertyActor: follower,
				vocab.PropertyObject: mapof.Any{
					vocab.PropertyID:   "https://remote.example/missing",
					vocab.PropertyType: vocab.ActivityTypeFollow,
				},
			})

			require.NoError(t, service.NotifyFromActivity(session, &user, activity))

			loaded := model.NewNotification()
			err := service.LoadByID(session, user.UserID, notification.NotificationID, &loaded)
			require.Equal(t, wantRemoved, derp.IsNotFound(err), "loading the FOLLOW notification: %v", err)
		})
	}

	test(vocab.ActivityTypeUndo, true)
	test(vocab.ActivityTypeDelete, false)
}

// saveFollowNotification stores a FOLLOW notification from this actor for this User
func saveFollowNotification(t *testing.T, session data.Session, userID primitive.ObjectID, actorURL string) model.Notification {

	t.Helper()

	notification := model.NewNotification()
	notification.UserID = userID
	notification.Type = model.NotificationTypeFollow
	notification.Actor.ProfileURL = actorURL
	notification.ActivityID = "https://remote.example/follows/" + notification.NotificationID.Hex()
	require.NoError(t, session.Collection("Notification").Save(&notification, "test setup"))

	return notification
}
