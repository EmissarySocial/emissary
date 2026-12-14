package mastodon

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/benpate/derp"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStreamingToken confirms the subprotocol wins over the query, which wins over the header
func TestStreamingToken(t *testing.T) {

	request := httptest.NewRequest("GET", "/api/v1/streaming?access_token=query", nil)
	request.Header.Set("Sec-WebSocket-Protocol", "protocol")
	request.Header.Set("Authorization", "Bearer header")
	require.Equal(t, "protocol", streamingToken(request))

	request.Header.Del("Sec-WebSocket-Protocol")
	require.Equal(t, "query", streamingToken(request))

	request = httptest.NewRequest("GET", "/api/v1/streaming", nil)
	request.Header.Set("Authorization", "Bearer header")
	require.Equal(t, "header", streamingToken(request))

	require.Equal(t, "", streamingToken(httptest.NewRequest("GET", "/api/v1/streaming", nil)))
}

// TestNewStreamingEvent confirms the payload is a JSON string that decodes to the entity
func TestNewStreamingEvent(t *testing.T) {

	event, err := newStreamingEvent(streamUser, "update", map[string]string{"id": "123"})
	require.NoError(t, err)

	encoded, err := json.Marshal(event)
	require.NoError(t, err)

	var frame map[string]any
	require.NoError(t, json.Unmarshal(encoded, &frame))
	require.Equal(t, []any{"user"}, frame["stream"])
	require.Equal(t, "update", frame["event"])

	payload, isString := frame["payload"].(string)
	require.True(t, isString, "the payload is a string, not a nested object")

	var entity map[string]string
	require.NoError(t, json.Unmarshal([]byte(payload), &entity))
	require.Equal(t, "123", entity["id"])
}

// TestStreamingSubscriptions confirms subscribe and unsubscribe
func TestStreamingSubscriptions(t *testing.T) {

	subs := newStreamingSubscriptions(model.Authorization{Scope: "read"})
	require.False(t, subs.has(streamUser))

	subs.set(streamUser, true)
	require.True(t, subs.has(streamUser))
	require.False(t, subs.has(streamUserNotification))

	subs.set(streamUser, false)
	require.False(t, subs.has(streamUser))
}

// TestStreamingEventsForMessage_Skips confirms unsubscribed or ID-less messages never reach the database
func TestStreamingEventsForMessage_Skips(t *testing.T) {

	auth := model.Authorization{UserID: primitive.NewObjectID(), Scope: "read"}
	subs := newStreamingSubscriptions(auth)
	subs.set(streamUser, true)

	// withRecord gives a message a record ID
	withRecord := func(message realtime.Message) realtime.Message {
		message.RecordID = primitive.NewObjectID()
		return message
	}

	// No record ID: nothing to load
	require.Empty(t, streamingEventsForMessage(nil, nil, auth, realtime.NewMessage_NewsItem(auth.UserID), subs))

	// Not subscribed: nothing to send
	none := newStreamingSubscriptions(auth)
	require.Empty(t, streamingEventsForMessage(nil, nil, auth, withRecord(realtime.NewMessage_NewsItem(auth.UserID)), none))
	require.Empty(t, streamingEventsForMessage(nil, nil, auth, withRecord(realtime.NewMessage_Notification(auth.UserID)), none))

	// A sent direct message only goes to the "direct" stream
	require.Empty(t, streamingEventsForMessage(nil, nil, auth, withRecord(realtime.NewMessage_DirectMessageSent(auth.UserID)), subs))

	// A saved Stream reaches only the "user" stream, and must name the Stream that changed
	require.Empty(t, streamingEventsForMessage(nil, nil, auth, withRecord(realtime.NewMessage_ChildUpdated(auth.UserID)), none))
	require.Empty(t, streamingEventsForMessage(nil, nil, auth, realtime.NewMessage_ChildUpdated(auth.UserID), subs))

	// Topics the stream does not carry are skipped, including a User's own save
	require.Empty(t, streamingEventsForMessage(nil, nil, auth, withRecord(realtime.NewMessage_Updated(auth.UserID)), subs))
	require.Empty(t, streamingEventsForMessage(nil, nil, auth, withRecord(realtime.NewMessage_ImportProgress(auth.UserID)), subs))
}

// TestWasJustEdited confirms only the save that an edit makes counts as that edit
func TestWasJustEdited(t *testing.T) {

	stream := model.NewStream()
	editedAt := time.Date(2026, 11, 12, 15, 0, 0, 0, time.UTC)

	// Never edited
	stream.UpdateDate = editedAt.UnixMilli()
	require.False(t, wasJustEdited(stream))

	// The edit's own save, a moment after EditDate was set
	stream.EditDate = editedAt.Unix()
	stream.UpdateDate = editedAt.Add(300 * time.Millisecond).UnixMilli()
	require.True(t, wasJustEdited(stream))

	// A later save, such as a new like, is not an edit
	stream.UpdateDate = editedAt.Add(10 * time.Minute).UnixMilli()
	require.False(t, wasJustEdited(stream))

	// A save recorded before the edit date cannot be the edit
	stream.UpdateDate = editedAt.Add(-time.Minute).UnixMilli()
	require.False(t, wasJustEdited(stream))
}

// TestRequireStreamingScope confirms only a token with a read scope may open a stream
func TestRequireStreamingScope(t *testing.T) {

	// Tokens that may not read the account are refused with a 401
	for _, scopes := range []string{"write:statuses", "profile", "write follow", "read:accounts", ""} {
		err := requireStreamingScope(model.Authorization{Scope: scopes})
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err), "scope %q", scopes)
	}

	// Tokens that may read at least one stream are let in
	for _, scopes := range []string{"read", "read:statuses", "read:notifications", "write read"} {
		require.NoError(t, requireStreamingScope(model.Authorization{Scope: scopes}), "scope %q", scopes)
	}
}

// TestCanStream confirms each stream needs the same read scope as its REST endpoints
func TestCanStream(t *testing.T) {

	read := model.Authorization{Scope: "read"}
	statuses := model.Authorization{Scope: "read:statuses"}
	notifications := model.Authorization{Scope: "read:notifications"}
	writeOnly := model.Authorization{Scope: "write:statuses"}

	// "read" covers every stream
	require.True(t, canStream(read, streamUser))
	require.True(t, canStream(read, streamUserNotification))
	require.True(t, canStream(read, streamDirect))

	// read:statuses covers the home feed and conversations, not notifications
	require.True(t, canStream(statuses, streamUser))
	require.True(t, canStream(statuses, streamDirect))
	require.False(t, canStream(statuses, streamUserNotification))

	// read:notifications covers only the notification stream
	require.True(t, canStream(notifications, streamUserNotification))
	require.False(t, canStream(notifications, streamUser))
	require.False(t, canStream(notifications, streamDirect))

	// A write-only token reads nothing, and an unknown stream is never allowed
	require.False(t, canStream(writeOnly, streamUser))
	require.False(t, canStream(writeOnly, streamDirect))
	require.False(t, canStream(read, "public"))
}

// TestStreamingSubscriptions_NeedsScope confirms a client cannot subscribe to a stream its token may not read
func TestStreamingSubscriptions_NeedsScope(t *testing.T) {

	subs := newStreamingSubscriptions(model.Authorization{Scope: "read:notifications"})

	subs.set(streamUser, true)
	subs.set(streamDirect, true)
	subs.set(streamUserNotification, true)

	require.False(t, subs.has(streamUser))
	require.False(t, subs.has(streamDirect))
	require.True(t, subs.has(streamUserNotification))
}

// TestNotificationStreamFor confirms "user" carries notifications only for a token that may read them
func TestNotificationStreamFor(t *testing.T) {

	// A token that reads statuses but not notifications gets none on "user"
	statuses := model.Authorization{Scope: "read:statuses"}
	statusSubs := newStreamingSubscriptions(statuses)
	statusSubs.set(streamUser, true)
	require.Equal(t, "", notificationStreamFor(statuses, statusSubs))

	// "read" gets them on "user"
	read := model.Authorization{Scope: "read"}
	readSubs := newStreamingSubscriptions(read)
	readSubs.set(streamUser, true)
	readSubs.set(streamUserNotification, true)
	require.Equal(t, streamUser, notificationStreamFor(read, readSubs))

	// read:notifications gets them on "user:notification"
	notifications := model.Authorization{Scope: "read:notifications"}
	notificationSubs := newStreamingSubscriptions(notifications)
	notificationSubs.set(streamUserNotification, true)
	require.Equal(t, streamUserNotification, notificationStreamFor(notifications, notificationSubs))
}

// hijackableRecorder is a ResponseRecorder whose connection can be taken over, like an HTTP/1.1 one
type hijackableRecorder struct {
	*httptest.ResponseRecorder
}

// Hijack satisfies http.Hijacker without a real connection
func (hijackableRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, nil
}

// TestCanHijack looks past middleware wrappers to the real connection, which HTTP/2 cannot hand over
func TestCanHijack(t *testing.T) {

	// A plain recorder stands in for HTTP/2: no Hijack at all
	require.False(t, canHijack(httptest.NewRecorder()))
	require.False(t, canHijack(echo.NewResponse(httptest.NewRecorder(), echo.New())))

	// An HTTP/1.1 connection can be taken over, even from behind Echo's wrapper
	require.True(t, canHijack(hijackableRecorder{httptest.NewRecorder()}))
	require.True(t, canHijack(echo.NewResponse(hijackableRecorder{httptest.NewRecorder()}, echo.New())))
}
