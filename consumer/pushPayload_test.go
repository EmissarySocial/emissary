package consumer

import (
	"strconv"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestNewPushPayloads_Bytes pins both encodings of one Notification, byte for byte
func TestNewPushPayloads_Bytes(t *testing.T) {

	notification := hndNotification(model.NotificationTypeLike)

	payloads, err := newPushPayloads("https://local.example", &notification)
	require.NoError(t, err)

	require.Equal(t,
		`{"title":"Bob liked your post","body":"Hello there","icon":"https://remote.example/bob.png","url":"https://local.example/note/1"}`,
		string(payloads.web),
	)

	require.Equal(t,
		`{"access_token":"","notification_id":`+strconv.FormatInt(model.MobileNotificationID(notification.NotificationID), 10)+`,"notification_type":"favourite","preferred_locale":"en","icon":"https://remote.example/bob.png","title":"Bob liked your post","body":"Hello there"}`,
		string(payloads.mobile),
	)
}

// TestNewPushPayloads_ZeroValue confirms that an empty Notification and an empty host still encode, for browsers alone
func TestNewPushPayloads_ZeroValue(t *testing.T) {

	payloads, err := newPushPayloads("", &model.Notification{})
	require.NoError(t, err)
	require.Equal(t, `{"title":"","body":"","url":"/@me/notifications"}`, string(payloads.web))
	require.Empty(t, payloads.mobile, "Mastodon has no type for it, so a mobile app could not show it")
}

// TestNewPushPayloads_HostIsNotValidated confirms that the host is joined to the path as it is given
func TestNewPushPayloads_HostIsNotValidated(t *testing.T) {

	notification := hndNotification(model.NotificationTypeDirect)
	notification.Actor.IconURL = ""

	payloads, err := newPushPayloads("not a host/", &notification)
	require.NoError(t, err)
	require.Equal(t, `{"title":"Bob sent you a message","body":"Hello there","url":"not a host//@me/conversations"}`, string(payloads.web))
}

// NOT COVERED: the two "Marshaling ... push payload" branches of newPushPayloads. Both payloads
// hold only strings and an int64, which encoding/json cannot fail to encode.

// FuzzNewPushPayloads confirms that any host and Notification text encode without an error
func FuzzNewPushPayloads(f *testing.F) {

	f.Add("https://local.example", "LIKE", "Bob", "Hello")
	f.Add("", "", "", "")
	f.Add("\xff", "DIRECT", "\x00", "<>&")

	f.Fuzz(func(t *testing.T, host string, notificationType string, name string, summary string) {

		notification := model.NewNotification()
		notification.Type = notificationType
		notification.Actor.Name = name
		notification.ObjectSummary = summary

		payloads, err := newPushPayloads(host, &notification)
		require.NoError(t, err)
		require.NotEmpty(t, payloads.web)
		require.Equal(t, notification.HasMastodonType(), len(payloads.mobile) > 0)
	})
}
