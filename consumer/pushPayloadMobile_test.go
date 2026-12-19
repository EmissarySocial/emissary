package consumer

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestMobileNotificationID gives two notifications made in the same moment different numbers
func TestMobileNotificationID(t *testing.T) {

	first := primitive.NewObjectID()
	second := primitive.NewObjectID()

	require.NotEqual(t, mobileNotificationID(first), mobileNotificationID(second))
	require.Positive(t, mobileNotificationID(first))
	require.Less(t, mobileNotificationID(first), int64(1)<<53, "JavaScript apps read it exactly")

	// A later notification gets a larger number
	later := primitive.NewObjectIDFromTimestamp(time.Now().Add(time.Hour))
	require.Greater(t, mobileNotificationID(later), mobileNotificationID(second))
}

// TestNewPushPayloads_DislikeNotForMobile keeps a DISLIKE off mobile apps, and still encodes one for browsers
func TestNewPushPayloads_DislikeNotForMobile(t *testing.T) {

	dislike := model.NewNotification()
	dislike.Type = model.NotificationTypeDislike

	payloads, err := newPushPayloads("https://example.com", &dislike)
	require.NoError(t, err)
	require.NotEmpty(t, payloads.web)
	require.Nil(t, payloads.mobile)

	like := model.NewNotification()
	like.Type = model.NotificationTypeLike

	payloads, err = newPushPayloads("https://example.com", &like)
	require.NoError(t, err)

	decoded := mobilePushPayload{}
	require.NoError(t, json.Unmarshal(payloads.mobile, &decoded))
	require.Equal(t, "favourite", decoded.NotificationType)
	require.Equal(t, mobileNotificationID(like.NotificationID), decoded.NotificationID)
}
