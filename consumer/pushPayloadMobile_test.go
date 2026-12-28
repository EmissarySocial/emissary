package consumer

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestNewMobilePushPayload_Bytes pins the exact JSON that a mobile app decrypts
func TestNewMobilePushPayload_Bytes(t *testing.T) {

	// check encodes one Notification and compares the bytes
	check := func(name string, notification model.Notification, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			encoded, err := json.Marshal(newMobilePushPayload(&notification))
			require.NoError(t, err)
			require.Equal(t, expected, string(encoded))
		})
	}

	const icon = `"icon":"https://remote.example/bob.png",`

	check("a like is a favourite",
		hndNotification(model.NotificationTypeLike),
		`{"access_token":"","notification_id":1700000000,"notification_type":"favourite","preferred_locale":"en",`+icon+`"title":"Bob liked your post","body":"Hello there"}`,
	)

	check("a boost is a reblog",
		hndNotification(model.NotificationTypeAnnounce),
		`{"access_token":"","notification_id":1700000000,"notification_type":"reblog","preferred_locale":"en",`+icon+`"title":"Bob boosted your post","body":"Hello there"}`,
	)

	check("a direct message is a mention",
		hndNotification(model.NotificationTypeDirect),
		`{"access_token":"","notification_id":1700000000,"notification_type":"mention","preferred_locale":"en",`+icon+`"title":"Bob sent you a message","body":"Hello there"}`,
	)

	check("a mention is a mention",
		hndNotification(model.NotificationTypeMention),
		`{"access_token":"","notification_id":1700000000,"notification_type":"mention","preferred_locale":"en",`+icon+`"title":"Bob mentioned you","body":"Hello there"}`,
	)

	check("a reply is a mention",
		hndNotification(model.NotificationTypeReply),
		`{"access_token":"","notification_id":1700000000,"notification_type":"mention","preferred_locale":"en",`+icon+`"title":"Bob replied to you","body":"Hello there"}`,
	)

	check("a quote is a quote",
		hndNotification(model.NotificationTypeQuote),
		`{"access_token":"","notification_id":1700000000,"notification_type":"quote","preferred_locale":"en",`+icon+`"title":"Bob quoted your post","body":"Hello there"}`,
	)

	check("a follow is a follow",
		hndNotification(model.NotificationTypeFollow),
		`{"access_token":"","notification_id":1700000000,"notification_type":"follow","preferred_locale":"en",`+icon+`"title":"Bob followed you","body":"Hello there"}`,
	)

	// Mastodon has no dislike, so the type is sent empty. A client may not know what to do with it.
	check("a dislike has no Mastodon type",
		hndNotification(model.NotificationTypeDislike),
		`{"access_token":"","notification_id":1700000000,"notification_type":"","preferred_locale":"en",`+icon+`"title":"Bob disliked your post","body":"Hello there"}`,
	)

	check("a zero-value Notification sends no icon and an ID of zero",
		model.Notification{},
		`{"access_token":"","notification_id":0,"notification_type":"","preferred_locale":"en","title":"","body":""}`,
	)

	largest := hndNotification(model.NotificationTypeLike)
	largest.CreateDate = math.MaxInt64
	largest.Actor.IconURL = ""

	check("the largest create date is sent whole",
		largest,
		`{"access_token":"","notification_id":9223372036854775807,"notification_type":"favourite","preferred_locale":"en","title":"Bob liked your post","body":"Hello there"}`,
	)

	negative := hndNotification(model.NotificationTypeLike)
	negative.CreateDate = -1
	negative.Actor.IconURL = ""

	check("a negative create date is sent as it is",
		negative,
		`{"access_token":"","notification_id":-1,"notification_type":"favourite","preferred_locale":"en","title":"Bob liked your post","body":"Hello there"}`,
	)
}

// TestNewMobilePushPayload_IDIsTheCreateDate confirms that two Notifications made in the same second share an ID
func TestNewMobilePushPayload_IDIsTheCreateDate(t *testing.T) {

	// This looks wrong for a client that keys on notification_id, and is what the code does today
	first := hndNotification(model.NotificationTypeLike)
	second := hndNotification(model.NotificationTypeFollow)

	require.NotEqual(t, first.NotificationID, second.NotificationID)
	require.Equal(t, newMobilePushPayload(&first).NotificationID, newMobilePushPayload(&second).NotificationID)
	require.Empty(t, newMobilePushPayload(&first).AccessToken)
}

// FuzzMobilePushPayload confirms that any Notification encodes to JSON that decodes to the same payload
func FuzzMobilePushPayload(f *testing.F) {

	f.Add("LIKE", "Bob", "https://remote.example/bob.png", "Hello", int64(1700000000))
	f.Add("", "", "", "", int64(0))
	f.Add("DISLIKE", "\xff", "\x00", "<script>", int64(math.MinInt64))
	f.Add("FOLLOW", " ", " ", "\u2028", int64(math.MaxInt64))

	f.Fuzz(func(t *testing.T, notificationType string, name string, icon string, summary string, createDate int64) {

		notification := model.NewNotification()
		notification.Type = notificationType
		notification.Actor.Name = name
		notification.Actor.IconURL = icon
		notification.ObjectSummary = summary
		notification.CreateDate = createDate

		payload := newMobilePushPayload(&notification)
		require.Equal(t, createDate, payload.NotificationID)
		require.Equal(t, "en", payload.PreferredLocale)
		require.Empty(t, payload.AccessToken)

		encoded, err := json.Marshal(payload)
		require.NoError(t, err)

		decoded := mobilePushPayload{}
		require.NoError(t, json.Unmarshal(encoded, &decoded))
		require.Equal(t, createDate, decoded.NotificationID)

		again, err := json.Marshal(decoded)
		require.NoError(t, err)
		require.Equal(t, string(encoded), string(again))
	})
}

// TestMobileNotificationID gives two notifications made in the same moment different numbers
func TestMobileNotificationID(t *testing.T) {

	first := primitive.NewObjectID()
	second := primitive.NewObjectID()

	require.NotEqual(t, model.MobileNotificationID(first), model.MobileNotificationID(second))
	require.Positive(t, model.MobileNotificationID(first))
	require.Less(t, model.MobileNotificationID(first), int64(1)<<53, "JavaScript apps read it exactly")

	// A later notification gets a larger number
	later := primitive.NewObjectIDFromTimestamp(time.Now().Add(time.Hour))
	require.Greater(t, model.MobileNotificationID(later), model.MobileNotificationID(second))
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
	require.Equal(t, model.MobileNotificationID(like.NotificationID), decoded.NotificationID)
}
