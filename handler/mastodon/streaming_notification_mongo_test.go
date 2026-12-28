package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/stretchr/testify/require"
)

// TestStreamingEventsForMessage_Dislike confirms that a DISLIKE is never streamed, and that a kind
// Mastodon can show still is
func TestStreamingEventsForMessage_Dislike(t *testing.T) {

	// Step 1: A domain, and a User subscribed to their own stream
	factory, session, auth := newSearchTestFactory(t)
	auth.Scope = "read"

	subs := newStreamingSubscriptions(auth)
	subs.set(streamUser, true)

	// Step 2: Save a Notification of the given type, then stream the message announcing it
	stream := func(notificationType string) []streamingEvent {

		notification := model.NewNotification()
		notification.UserID = auth.UserID
		notification.Type = notificationType
		notification.Actor.ProfileURL = "https://remote.example/users/ann"
		require.NoError(t, session.Collection("Notification").Save(&notification, "Fixture"))

		message := realtime.NewMessage_Notification(auth.UserID)
		message.RecordID = notification.NotificationID

		return streamingEventsForMessage(factory, session, auth, message, subs)
	}

	// Step 3: A DISLIKE has no Mastodon type, so nothing is sent
	require.Empty(t, stream(model.NotificationTypeDislike), "a DISLIKE is not streamed")

	// Step 4: A follow is sent, as before
	require.Len(t, stream(model.NotificationTypeFollow), 1, "a follow is streamed")

	// Thumbs down, volume off
}
