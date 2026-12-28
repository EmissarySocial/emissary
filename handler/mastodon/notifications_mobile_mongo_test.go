package mastodon

import (
	"net/http"
	"testing"

	"strconv"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestLoadNotification_MobileID opens a Notification by the number its push carried, and never
// another user's
func TestLoadNotification_MobileID(t *testing.T) {

	// Step 1: A domain, and two Notifications from the same second: one for the User, one for someone else
	factory, session, auth := newSearchTestFactory(t)

	mine := model.NewNotification()
	mine.UserID = auth.UserID
	mine.Type = model.NotificationTypeLike
	require.NoError(t, session.Collection("Notification").Save(&mine, "Fixture"))

	theirs := model.NewNotification()
	theirs.NotificationID = mine.NotificationID
	theirs.NotificationID[11]++ // The next counter, in the same second
	theirs.UserID = primitive.NewObjectID()
	theirs.Type = model.NotificationTypeLike
	require.NoError(t, session.Collection("Notification").Save(&theirs, "Fixture"))

	// Step 2: The push's number opens the User's own Notification
	found := model.NewNotification()
	require.NoError(t, loadNotification(factory, session, auth.UserID, strconv.FormatInt(model.MobileNotificationID(mine.NotificationID), 10), &found))
	require.Equal(t, mine.NotificationID, found.NotificationID)

	// Step 3: RULE: Another user's number, from that same second, is not found
	err := loadNotification(factory, session, auth.UserID, strconv.FormatInt(model.MobileNotificationID(theirs.NotificationID), 10), &found)
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))

	// Step 4: The hex ID still works, and anything else is a bad request
	require.NoError(t, loadNotification(factory, session, auth.UserID, mine.NotificationID.Hex(), &found))
	require.Equal(t, http.StatusBadRequest, derp.ErrorCode(loadNotification(factory, session, auth.UserID, "not-an-id", &found)))

	// Return to sender
}
