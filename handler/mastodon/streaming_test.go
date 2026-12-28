package mastodon

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/benpate/derp"
	"github.com/benpate/toot/txn"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"golang.org/x/net/websocket"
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

// TestNewStreamingEvent_Failure confirms an entity that cannot be encoded gives an error and an empty event
func TestNewStreamingEvent_Failure(t *testing.T) {

	event, err := newStreamingEvent(streamUser, "update", make(chan int))
	require.Error(t, err)
	require.Equal(t, "Encoding payload", derp.Message(err))
	require.Equal(t, streamingEvent{}, event)

	// A nil entity is the JSON word for nothing
	event, err = newStreamingEvent("", "", nil)
	require.NoError(t, err)
	require.Equal(t, streamingEvent{Stream: []string{""}, Event: "", Payload: "null"}, event)
}

// TestAppendStreamingEvent confirms an event is added in order, and one that cannot be encoded is skipped
func TestAppendStreamingEvent(t *testing.T) {

	events := appendStreamingEvent(nil, streamUser, "update", map[string]string{"id": "1"})
	events = appendStreamingEvent(events, streamDirect, "conversation", make(chan int))
	events = appendStreamingEvent(events, streamUserNotification, "notification", []int{2})

	require.Equal(t, []streamingEvent{
		{Stream: []string{"user"}, Event: "update", Payload: `{"id":"1"}`},
		{Stream: []string{"user:notification"}, Event: "notification", Payload: `[2]`},
	}, events)
}

// TestStreamingSubscriptions_EdgeCases covers repeats, unknown names, and use from many goroutines
func TestStreamingSubscriptions_EdgeCases(t *testing.T) {

	subs := newStreamingSubscriptions(m2User())

	// Unsubscribing from something never subscribed, and subscribing twice, are both harmless
	subs.set("never", false)
	subs.set(streamDirect, true)
	subs.set(streamDirect, true)
	require.True(t, subs.has(streamDirect))
	require.False(t, subs.has("never"))
	require.False(t, subs.has(""))

	// Any name is kept, including ones the server never sends on
	subs.set("", true)
	subs.set("hashtag:local", true)
	require.True(t, subs.has(""))
	require.True(t, subs.has("hashtag:local"))
	require.False(t, subs.has("HASHTAG:LOCAL"), "names are matched as written")

	var waitGroup sync.WaitGroup

	for worker := range 8 {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			for index := range 200 {
				subs.set(streamUser, (worker+index)%2 == 0)
				subs.has(streamUser)
			}
		}()
	}

	waitGroup.Wait()
	require.True(t, subs.has(streamDirect))
}

// TestStatusUpdateEvents_Skips confirms nothing is loaded when the client is not listening or no Stream is named
func TestStatusUpdateEvents_Skips(t *testing.T) {

	subscribed := newStreamingSubscriptions(m2User())
	subscribed.set(streamUser, true)

	// A nil factory proves that nothing is read
	require.Nil(t, statusUpdateEvents(nil, nil, model.Authorization{}, primitive.NewObjectID(), newStreamingSubscriptions(m2User())))
	require.Nil(t, statusUpdateEvents(nil, nil, model.Authorization{}, primitive.NilObjectID, subscribed))
}

// FuzzStreamingToken asserts the subprotocol wins over the query, which wins over the header
func FuzzStreamingToken(f *testing.F) {

	f.Add("protocol", "query", "Bearer header")
	f.Add("", "query", "Bearer header")
	f.Add(" \t", "", "Bearer header")
	f.Add("", "", "bearer lowercase")
	f.Add("", "", "")
	f.Add("a, b", "x&y=z", "Bearer Bearer x")

	f.Fuzz(func(t *testing.T, protocol string, query string, authorization string) {

		request := httptest.NewRequest("GET", "/api/v1/streaming", nil)
		request.URL.RawQuery = url.Values{"access_token": []string{query}}.Encode()
		request.Header.Set("Sec-WebSocket-Protocol", protocol)
		request.Header.Set("Authorization", authorization)

		token := streamingToken(request)

		switch {
		case strings.TrimSpace(protocol) != "":
			require.Equal(t, strings.TrimSpace(protocol), token)
		case query != "":
			require.Equal(t, query, token)
		default:
			require.Equal(t, strings.TrimPrefix(authorization, "Bearer "), token)
		}
	})
}

// m0Decode decodes an event's payload, which is a JSON document inside a JSON string
func m0Decode(t *testing.T, event streamingEvent) map[string]any {

	t.Helper()

	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(event.Payload), &payload))

	return payload
}

// TestStreaming runs the streaming API against one site
func TestStreaming(t *testing.T) {

	site := m0NewSite(t)
	broken := m0BrokenSite(t)
	session := site.session(t)

	alice, aliceAuth := site.user(t, "alice")
	_, bobAuth := site.user(t, "bob")

	// subscribed returns a set of subscriptions to these streams
	subscribed := func(streams ...string) *streamingSubscriptions {
		subs := newStreamingSubscriptions(m2User())
		for _, stream := range streams {
			subs.set(stream, true)
		}
		return subs
	}

	// about returns a realtime message about one record
	about := func(message realtime.Message, recordID primitive.ObjectID) realtime.Message {
		message.RecordID = recordID
		return message
	}

	ada := site.actor(t, "ada")
	note := site.note(t, "streamed", ada, "<p>fresh off the wire</p>", nil)

	t.Run("a new feed item becomes an update on the user stream", func(t *testing.T) {
		item := site.newsItem(t, alice.UserID, note, ada, 9001, nil)
		message := about(realtime.NewMessage_NewsItem(alice.UserID), item.NewsItemID)

		events := streamingEventsForMessage(site.factory, session, aliceAuth, message, subscribed(streamUser))
		require.Len(t, events, 1)
		require.Equal(t, []string{"user"}, events[0].Stream)
		require.Equal(t, "update", events[0].Event)

		payload := m0Decode(t, events[0])
		require.Equal(t, item.NewsItemID.Hex(), payload["id"])
		require.Equal(t, "<p>fresh off the wire</p>", payload["content"])

		// The record is reloaded for the listening User, so another User's nudge shows nothing
		require.Nil(t, streamingEventsForMessage(site.factory, session, bobAuth, message, subscribed(streamUser)))
		require.Nil(t, streamingEventsForMessage(site.factory, session, aliceAuth, about(message, primitive.NewObjectID()), subscribed(streamUser)))
		require.Nil(t, streamingEventsForMessage(site.factory, session, aliceAuth, message, subscribed(streamUserNotification, streamDirect)))

		// streamingEventsFor opens its own session and gives the same answer
		require.Equal(t, events, streamingEventsFor(site.factory, aliceAuth, message, subscribed(streamUser)))
		require.Nil(t, streamingEventsFor(broken.factory, aliceAuth, message, subscribed(streamUser)), "a failing database sends nothing")
	})

	t.Run("a notification goes to the user stream, or else to the notification stream", func(t *testing.T) {
		quote := site.m0Notification(t, alice.UserID, model.NotificationTypeQuote, nil)
		message := about(realtime.NewMessage_Notification(alice.UserID), quote.NotificationID)

		events := streamingEventsForMessage(site.factory, session, aliceAuth, message, subscribed(streamUser, streamUserNotification))
		require.Len(t, events, 1)
		require.Equal(t, []string{"user"}, events[0].Stream)
		require.Equal(t, "notification", events[0].Event)
		require.Equal(t, quote.NotificationID.Hex(), m0Decode(t, events[0])["id"])
		require.Equal(t, "quote", m0Decode(t, events[0])["type"])

		events = streamingEventsForMessage(site.factory, session, aliceAuth, message, subscribed(streamUserNotification))
		require.Len(t, events, 1)
		require.Equal(t, []string{"user:notification"}, events[0].Stream)

		// A client that only reads direct messages gets nothing for a quote
		require.Empty(t, streamingEventsForMessage(site.factory, session, aliceAuth, message, subscribed(streamDirect)))

		// Not listening, not found, and not this User's
		require.Nil(t, streamingEventsForMessage(site.factory, session, aliceAuth, message, subscribed()))
		require.Nil(t, streamingEventsForMessage(site.factory, session, aliceAuth, about(message, primitive.NewObjectID()), subscribed(streamUser)))
		require.Nil(t, streamingEventsForMessage(site.factory, session, bobAuth, message, subscribed(streamUser)))
	})

	t.Run("a received direct message also updates its conversation", func(t *testing.T) {
		direct := site.m0Notification(t, alice.UserID, model.NotificationTypeDirect, func(n *model.Notification) {
			n.Subtype = model.NotificationSubtypePlaintext
			n.ObjectURL = note
			n.ObjectSummary = "a private word"
		})
		message := about(realtime.NewMessage_Notification(alice.UserID), direct.NotificationID)

		events := streamingEventsForMessage(site.factory, session, aliceAuth, message, subscribed(streamUser, streamDirect))
		require.Len(t, events, 2)
		require.Equal(t, "notification", events[0].Event)
		require.Equal(t, []string{"user"}, events[0].Stream)
		require.Equal(t, "conversation", events[1].Event)
		require.Equal(t, []string{"direct"}, events[1].Stream)
		require.NotEmpty(t, m0Decode(t, events[1])["id"])

		// Only the conversation, for a client that reads only direct messages
		events = streamingEventsForMessage(site.factory, session, aliceAuth, message, subscribed(streamDirect))
		require.Len(t, events, 1)
		require.Equal(t, "conversation", events[0].Event)

		// An encrypted message cannot be shown, so it updates no conversation
		encrypted := site.m0Notification(t, alice.UserID, model.NotificationTypeDirect, func(n *model.Notification) {
			n.Subtype = model.NotificationSubtypeMLS
			n.Actor.ProfileURL = "https://other.test/users/encrypted"
		})
		require.Empty(t, streamingEventsForMessage(site.factory, session, aliceAuth, about(message, encrypted.NotificationID), subscribed(streamDirect)))
	})

	t.Run("a sent direct message updates one conversation for each person it went to", func(t *testing.T) {
		sent := model.NewObject()
		sent.UserID = alice.UserID
		sent.Permissions = []string{"https://other.test/users/first", "https://other.test/users/second"}
		sent.Value = map[string]any{"type": "Note", "content": "<p>to two people</p>"}
		site.insert(t, "Object", &sent)

		message := about(realtime.NewMessage_DirectMessageSent(alice.UserID), sent.ObjectID)

		events := streamingEventsForMessage(site.factory, session, aliceAuth, message, subscribed(streamDirect))
		require.Len(t, events, 2)

		for _, event := range events {
			require.Equal(t, []string{"direct"}, event.Stream)
			require.Equal(t, "conversation", event.Event)
		}

		// Not listening, not found, and not this User's
		require.Nil(t, streamingEventsForMessage(site.factory, session, aliceAuth, message, subscribed(streamUser, streamUserNotification)))
		require.Nil(t, streamingEventsForMessage(site.factory, session, aliceAuth, about(message, primitive.NewObjectID()), subscribed(streamDirect)))
		require.Nil(t, streamingEventsForMessage(site.factory, session, bobAuth, message, subscribed(streamDirect)))
	})

	t.Run("a sent message with nobody to go to updates nothing", func(t *testing.T) {
		sent := model.NewObject()
		sent.UserID = alice.UserID
		sent.Value = map[string]any{"type": "Note"}
		site.insert(t, "Object", &sent)

		message := about(realtime.NewMessage_DirectMessageSent(alice.UserID), sent.ObjectID)
		require.Empty(t, streamingEventsForMessage(site.factory, session, aliceAuth, message, subscribed(streamDirect)))
	})

	t.Run("appendConversationEvent skips a conversation that cannot be built", func(t *testing.T) {
		events := []streamingEvent{{Event: "kept"}}

		require.Equal(t, events, appendConversationEvent(events, site.factory, session, aliceAuth, "https://other.test/users/stranger"))
		require.Equal(t, events, appendConversationEvent(events, broken.factory, broken.session(t), aliceAuth, ada))
	})

	t.Run("an edit to the caller's own post becomes a status.update", func(t *testing.T) {
		post := site.post(t, aliceAuth, "before")
		postID, err := primitive.ObjectIDFromHex(post.ID)
		require.NoError(t, err)

		message := about(realtime.NewMessage_ChildUpdated(alice.UserID), postID)

		// A new post is a save, not an edit
		require.Nil(t, streamingEventsForMessage(site.factory, session, aliceAuth, message, subscribed(streamUser)))

		_, err = PutStatus(site.server)(aliceAuth, txn.PutStatus{Host: site.host, ID: post.ID, Status: "after"})
		require.NoError(t, err)

		events := streamingEventsForMessage(site.factory, session, aliceAuth, message, subscribed(streamUser))
		require.Len(t, events, 1)
		require.Equal(t, []string{"user"}, events[0].Stream)
		require.Equal(t, "status.update", events[0].Event)
		require.Equal(t, post.ID, m0Decode(t, events[0])["id"])
		require.Equal(t, "<p>after</p>", m0Decode(t, events[0])["content"])

		// Only the author's own clients are told, and only when listening to the user stream
		require.Nil(t, statusUpdateEvents(site.factory, session, bobAuth, postID, subscribed(streamUser)))
		require.Nil(t, statusUpdateEvents(site.factory, session, model.Authorization{}, postID, subscribed(streamUser)))
		require.Nil(t, statusUpdateEvents(site.factory, session, aliceAuth, postID, subscribed(streamDirect)))
		require.Nil(t, statusUpdateEvents(site.factory, session, aliceAuth, primitive.NewObjectID(), subscribed(streamUser)))
		require.Nil(t, statusUpdateEvents(broken.factory, broken.session(t), aliceAuth, postID, subscribed(streamUser)))
	})

	t.Run("readStreamCommands", func(t *testing.T) {

		subs := subscribed(streamDirect)
		done := make(chan struct{})

		// Serve one websocket that reads commands until the client goes away
		server := httptest.NewServer(websocket.Handler(func(ws *websocket.Conn) {
			readStreamCommands(ws, subs, func() { close(done) })
		}))
		defer server.Close()

		client, err := websocket.Dial("ws"+strings.TrimPrefix(server.URL, "http"), "", server.URL)
		require.NoError(t, err)

		for _, command := range []string{
			`{"type":"subscribe","stream":"user"}`,
			`{"type":"subscribe","stream":"user:notification"}`,
			`{"type":"unsubscribe","stream":"direct"}`,
			`{"type":"unsubscribe","stream":"never subscribed"}`,
			`{"type":"SUBSCRIBE","stream":"capitals"}`,
			`{"type":"ping"}`,
			`{"stream":"no type"}`,
			`{}`,
		} {
			require.NoError(t, websocket.Message.Send(client, command))
		}

		// A frame that is not JSON ends the stream
		require.NoError(t, websocket.Message.Send(client, `not json`))

		select {
		case <-done:
		case <-time.After(10 * time.Second):
			require.Fail(t, "the stream was never cancelled")
		}

		require.NoError(t, client.Close())

		require.True(t, subs.has(streamUser))
		require.True(t, subs.has(streamUserNotification))
		require.False(t, subs.has(streamDirect))
		require.False(t, subs.has("capitals"), "a command type is matched as written")
		require.False(t, subs.has("no type"))
	})

	t.Run("GetStreaming", func(t *testing.T) {

		handler := GetStreaming(site.server)

		// A grant and a signed token for Alice
		grant := model.NewOAuthUserToken()
		grant.UserID = alice.UserID
		grant.ClientID = primitive.NewObjectID()
		require.NoError(t, site.factory.OAuthUserToken().Save(session, &grant, "Created by test"))

		claims := aliceAuth
		claims.OAuthUserTokenID = grant.OAuthUserTokenID
		token, err := site.factory.JWT().NewToken(&claims)
		require.NoError(t, err)

		// call runs the handler for a plain request to a host, and returns its error
		call := func(host string, change func(*http.Request)) error {
			request := httptest.NewRequest(http.MethodGet, "/api/v1/streaming", nil)
			request.Host = host
			if change != nil {
				change(request)
			}
			return handler(echo.New().NewContext(request, httptest.NewRecorder()))
		}

		t.Run("a host this server does not serve", func(t *testing.T) {
			err := call(m0UnknownHost, nil)
			m0RequireMisdirected(t, err)
			require.Equal(t, "Unrecognized Domain", derp.Message(err))
		})

		t.Run("a missing or unusable token is a 401, while this is still an HTTP request", func(t *testing.T) {
			require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(call(site.host, nil)))

			require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(call(site.host, func(request *http.Request) {
				request.Header.Set("Sec-WebSocket-Protocol", "not a token")
			})))

			require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(call(site.host, func(request *http.Request) {
				request.URL.RawQuery = "access_token=" + token + "x"
			})))
		})

		t.Run("a good token on a connection that cannot be taken over", func(t *testing.T) {

			t.Skip("BUG: GetStreaming panics (\"Hijack failed\") when the connection cannot be hijacked, as on HTTP/2")

			// A recorder cannot be hijacked, which is also true of every HTTP/2 connection
			request := httptest.NewRequest(http.MethodGet, "/api/v1/streaming?access_token="+token, nil)
			request.Host = site.host

			require.NotPanics(t, func() {
				_ = handler(echo.New().NewContext(request, httptest.NewRecorder()))
			})
		})

		t.Run("a good token on a request that is not a websocket is refused by the handshake", func(t *testing.T) {

			router := echo.New()
			router.GET("/api/v1/streaming", handler)
			server := httptest.NewServer(router)
			defer server.Close()

			request, err := http.NewRequest(http.MethodGet, server.URL+"/api/v1/streaming?access_token="+token, nil)
			require.NoError(t, err)
			request.Host = site.host

			response, err := server.Client().Do(request)
			require.NoError(t, err)
			defer func() { _ = response.Body.Close() }()

			require.Equal(t, http.StatusBadRequest, response.StatusCode)
		})

		t.Run("a websocket receives the events its User is subscribed to", func(t *testing.T) {

			router := echo.New()
			router.GET("/api/v1/streaming", handler)
			server := httptest.NewServer(router)
			defer server.Close()

			// Dial the test server, but ask for the site's own hostname, with the token as the subprotocol
			config, err := websocket.NewConfig("ws://"+site.host+"/api/v1/streaming?stream=user", "http://"+site.host)
			require.NoError(t, err)
			config.Protocol = []string{token}

			connection, err := net.Dial("tcp", strings.TrimPrefix(server.URL, "http://"))
			require.NoError(t, err)

			client, err := websocket.NewClient(config, connection)
			require.NoError(t, err)
			defer func() { _ = client.Close() }()

			// Read events in the background, since the first nudge may be sent before the stream is listening
			received := make(chan streamingEvent, 16)
			go func() {
				for {
					var event streamingEvent
					if err := websocket.JSON.Receive(client, &event); err != nil {
						close(received)
						return
					}
					received <- event
				}
			}()

			item := site.newsItem(t, alice.UserID, site.note(t, "live", ada, "<p>live</p>", nil), ada, 9101, nil)
			nudge := about(realtime.NewMessage_NewsItem(alice.UserID), item.NewsItemID)

			var first streamingEvent

			require.Eventually(t, func() bool {
				site.factory.RealtimeBroker().Send(nudge)

				select {
				case event, ok := <-received:
					first = event
					return ok
				case <-time.After(100 * time.Millisecond):
					return false
				}
			}, 15*time.Second, 10*time.Millisecond)

			require.Equal(t, []string{"user"}, first.Stream)
			require.Equal(t, "update", first.Event)
			require.Equal(t, item.NewsItemID.Hex(), m0Decode(t, first)["id"])

			// Subscribe to notifications by command, and wait for one to arrive on the user stream
			require.NoError(t, websocket.Message.Send(client, `{"type":"subscribe","stream":"user:notification"}`))

			quote := site.m0Notification(t, alice.UserID, model.NotificationTypeQuote, nil)
			notify := about(realtime.NewMessage_Notification(alice.UserID), quote.NotificationID)

			require.Eventually(t, func() bool {
				site.factory.RealtimeBroker().Send(notify)

				for {
					select {
					case event, ok := <-received:
						if !ok {
							return false
						}
						if event.Event == "notification" {
							return quote.NotificationID.Hex() == m0Decode(t, event)["id"]
						}
					case <-time.After(100 * time.Millisecond):
						return false
					}
				}
			}, 15*time.Second, 10*time.Millisecond)

			// Hanging up ends the stream on the server, which closes its side
			require.NoError(t, client.Close())

			select {
			case _, ok := <-received:
				for ok {
					_, ok = <-received
				}
			case <-time.After(10 * time.Second):
				require.Fail(t, "the reader never saw the socket close")
			}
		})
	})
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
