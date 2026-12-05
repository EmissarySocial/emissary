package consumer

import (
	"encoding/json"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// hndNotification returns an unread Notification of the given type, from an actor named Bob
func hndNotification(notificationType string) model.Notification {

	notification := model.NewNotification()
	notification.Type = notificationType
	notification.Actor.Name = "Bob"
	notification.Actor.Username = "@bob@remote.example"
	notification.Actor.IconURL = "https://remote.example/bob.png"
	notification.ObjectURL = "https://local.example/note/1"
	notification.ObjectSummary = "Hello there"
	notification.CreateDate = 1700000000

	return notification
}

// TestNewWebPushPayload_Bytes pins the exact JSON that the browser's service worker receives
func TestNewWebPushPayload_Bytes(t *testing.T) {

	// check encodes one Notification and compares the bytes
	check := func(name string, notification model.Notification, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			encoded, err := json.Marshal(newWebPushPayload("https://local.example", &notification))
			require.NoError(t, err)
			require.Equal(t, expected, string(encoded))
		})
	}

	check("a like links to the post that was liked",
		hndNotification(model.NotificationTypeLike),
		`{"title":"Bob liked your post","body":"Hello there","icon":"https://remote.example/bob.png","url":"https://local.example/note/1"}`,
	)

	check("a mention links to the notifications page",
		hndNotification(model.NotificationTypeMention),
		`{"title":"Bob mentioned you","body":"Hello there","icon":"https://remote.example/bob.png","url":"https://local.example/@me/notifications"}`,
	)

	check("a direct message links to the conversations page",
		hndNotification(model.NotificationTypeDirect),
		`{"title":"Bob sent you a message","body":"Hello there","icon":"https://remote.example/bob.png","url":"https://local.example/@me/conversations"}`,
	)

	withoutIcon := hndNotification(model.NotificationTypeFollow)
	withoutIcon.Actor.IconURL = ""
	withoutIcon.ObjectSummary = ""

	check("an actor with no icon sends no icon, and an empty body is still sent",
		withoutIcon,
		`{"title":"Bob followed you","body":"","url":"https://local.example/@me/notifications"}`,
	)

	check("a zero-value Notification",
		model.Notification{},
		`{"title":"","body":"","url":"https://local.example/@me/notifications"}`,
	)

	markup := hndNotification(model.NotificationTypeReply)
	markup.Actor.Name = `<b>Bob</b> & "Co"`
	markup.ObjectSummary = "line one\nline two \u2028 \U0001F600"

	check("markup and control characters are escaped the way encoding/json escapes them",
		markup,
		`{"title":"\u003cb\u003eBob\u003c/b\u003e \u0026 \"Co\" replied to you","body":"line one\nline two \u2028 😀","icon":"https://remote.example/bob.png","url":"https://local.example/@me/notifications"}`,
	)

	invalid := hndNotification(model.NotificationTypeQuote)
	invalid.Actor.Name = "B\xffb"
	invalid.ObjectSummary = "\xfe"

	check("invalid UTF-8 becomes the replacement character",
		invalid,
		`{"title":"B`+"\ufffd"+`b quoted your post","body":"`+"\ufffd"+`","icon":"https://remote.example/bob.png","url":"https://local.example/@me/notifications"}`,
	)
}

// TestNotificationTitle_ActorFallbacks pins what names the actor when the actor has no display name
func TestNotificationTitle_ActorFallbacks(t *testing.T) {

	// check builds a like from the given actor and compares its title
	check := func(name string, actor model.PersonLink, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			notification := model.NewNotification()
			notification.Type = model.NotificationTypeLike
			notification.Actor = actor
			require.Equal(t, expected, notificationTitle(&notification))
		})
	}

	userID := primitive.NewObjectID()

	check("the name comes first", model.PersonLink{Name: "Bob", Username: "@bob@remote.example"}, "Bob liked your post")
	check("then the username", model.PersonLink{Username: "@bob@remote.example", ProfileURL: "https://remote.example/@bob"}, "@bob@remote.example liked your post")
	check("then the profile URL", model.PersonLink{ProfileURL: "https://remote.example/@bob", EmailAddress: "bob@remote.example"}, "https://remote.example/@bob liked your post")
	check("then the email address", model.PersonLink{EmailAddress: "bob@remote.example", UserID: userID}, "bob@remote.example liked your post")
	check("an actor with nothing leaves the verb alone", model.PersonLink{}, " liked your post")
	check("a name of whitespace is used as it is", model.PersonLink{Name: " ", Username: "@bob"}, "  liked your post")
}

// TestNotificationTitle_UnknownTypes confirms that a type outside the list gives the actor's name alone
func TestNotificationTitle_UnknownTypes(t *testing.T) {

	for _, notificationType := range []string{"", "like", "Like", " LIKE", "LIKE ", "\x00", "\xff"} {
		notification := hndNotification(notificationType)
		require.Equal(t, "Bob", notificationTitle(&notification), "type %q", notificationType)
	}
}

// TestNotificationURL pins where each type of Notification sends the person who clicks it
func TestNotificationURL(t *testing.T) {

	const host = "https://local.example"
	const objectURL = "https://local.example/note/1"

	// check builds one Notification and compares its URL
	check := func(name string, notificationType string, objectURL string, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			notification := model.NewNotification()
			notification.Type = notificationType
			notification.ObjectURL = objectURL
			require.Equal(t, expected, notificationURL(host, &notification))
		})
	}

	check("a like opens the post", model.NotificationTypeLike, objectURL, objectURL)
	check("a dislike opens the post", model.NotificationTypeDislike, objectURL, objectURL)
	check("a boost opens the post", model.NotificationTypeAnnounce, objectURL, objectURL)

	check("a like with no post opens the notifications page", model.NotificationTypeLike, "", host+"/@me/notifications")
	check("a dislike with no post opens the notifications page", model.NotificationTypeDislike, "", host+"/@me/notifications")
	check("a boost with no post opens the notifications page", model.NotificationTypeAnnounce, "", host+"/@me/notifications")

	check("a mention opens the notifications page", model.NotificationTypeMention, objectURL, host+"/@me/notifications")
	check("a reply opens the notifications page", model.NotificationTypeReply, objectURL, host+"/@me/notifications")
	check("a follow opens the notifications page", model.NotificationTypeFollow, objectURL, host+"/@me/notifications")
	check("an unknown type opens the notifications page", "BOGUS", objectURL, host+"/@me/notifications")
	check("an empty type opens the notifications page", "", objectURL, host+"/@me/notifications")

	check("a direct message opens the conversations page", model.NotificationTypeDirect, objectURL, host+"/@me/conversations")
	check("a direct message with no post opens the conversations page", model.NotificationTypeDirect, "", host+"/@me/conversations")

	// The post's URL is returned as stored, wherever it points
	check("a like of a remote post opens that remote address", model.NotificationTypeLike, "https://remote.example/x", "https://remote.example/x")
	check("a like whose post is not a web address returns it unchanged", model.NotificationTypeLike, "javascript:alert(1)", "javascript:alert(1)")

	t.Run("an empty host gives a relative address", func(t *testing.T) {
		notification := model.NewNotification()
		require.Equal(t, "/@me/notifications", notificationURL("", &notification))
	})
}

// FuzzWebPushPayload confirms that any Notification encodes to JSON that decodes to the same payload
func FuzzWebPushPayload(f *testing.F) {

	f.Add("https://local.example", "LIKE", "Bob", "@bob", "https://remote.example/bob.png", "https://local.example/1", "Hello")
	f.Add("", "", "", "", "", "", "")
	f.Add("https://local.example", "DIRECT", "<b>", "\xff", "\x00", "javascript:alert(1)", "\u2028")
	f.Add("x", "BOGUS", " ", " ", " ", " ", " ")

	f.Fuzz(func(t *testing.T, host string, notificationType string, name string, username string, icon string, objectURL string, summary string) {

		notification := model.NewNotification()
		notification.Type = notificationType
		notification.Actor.Name = name
		notification.Actor.Username = username
		notification.Actor.IconURL = icon
		notification.ObjectURL = objectURL
		notification.ObjectSummary = summary

		payload := newWebPushPayload(host, &notification)

		// The URL is the post itself, or a page under the host
		if (payload.URL != objectURL) && (payload.URL != host+"/@me/notifications") && (payload.URL != host+"/@me/conversations") {
			t.Fatalf("unexpected URL %q", payload.URL)
		}

		encoded, err := json.Marshal(payload)
		require.NoError(t, err)

		decoded := webPushPayload{}
		require.NoError(t, json.Unmarshal(encoded, &decoded))

		// Encoding the decoded value again gives the same bytes, invalid UTF-8 having been replaced once
		again, err := json.Marshal(decoded)
		require.NoError(t, err)
		require.Equal(t, string(encoded), string(again))
	})
}
