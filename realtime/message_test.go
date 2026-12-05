package realtime

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestNewMessage_FixedData pins every constructor whose data is a fixed string
func TestNewMessage_FixedData(t *testing.T) {

	objectID := primitive.NewObjectID()

	// check defines one constructor case, run for a real ID and for the zero ID
	check := func(name string, constructor func(primitive.ObjectID) Message, topic int, eventIsHex bool, event string, data string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			for _, id := range []primitive.ObjectID{objectID, primitive.NilObjectID} {

				want := Message{ObjectID: id, Topic: topic, Event: event, Data: data}

				if eventIsHex {
					want.Event = id.Hex()
				}

				require.Equal(t, want, constructor(id))
			}
		})
	}

	check("ChildUpdated is named by the object's hex ID", NewMessage_ChildUpdated, TopicChildUpdated, true, "", "child updated")
	check("FollowingUpdated is named by the object's hex ID", NewMessage_FollowingUpdated, TopicFollowingUpdated, true, "", "following updated")
	check("ImportProgress is named by the object's hex ID", NewMessage_ImportProgress, TopicImportProgress, true, "", "import progress")
	check("NewReplies is named by the object's hex ID", NewMessage_NewReplies, TopicNewReplies, true, "", "new replies")
	check("StreamSourceUpdated is named by the object's hex ID", NewMessage_StreamSourceUpdated, TopicStreamSourceUpdated, true, "", "stream source updated")
	check("Updated is named by the object's hex ID", NewMessage_Updated, TopicUpdated, true, "", "updated")
	check("Notification uses the default event", NewMessage_Notification, TopicNotification, false, "", "notification")
	check("NewsItem uses a fixed event name", NewMessage_NewsItem, TopicNewsItem, false, "news-item", "news item")
	check("DirectMessageSent uses a fixed event name", NewMessage_DirectMessageSent, TopicDirectMessageSent, false, "direct-message-sent", "direct message sent")
}

// TestNewMessage_CallerData pins every constructor that passes the caller's data through
func TestNewMessage_CallerData(t *testing.T) {

	objectID := primitive.NewObjectID()

	// check defines one constructor case, run over several classes of data
	check := func(name string, constructor func(primitive.ObjectID, string) Message, topic int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			for _, data := range []string{"", "https://example.com/activity/1", " \t\n", "data: injected\n\nevent: x", "日本語", "\xff\xfe", strings.Repeat("x", 1<<16)} {
				want := Message{ObjectID: objectID, Topic: topic, Event: "", Data: data}
				require.Equal(t, want, constructor(objectID, data))
			}

			require.Equal(t, Message{Topic: topic, Data: "x"}, constructor(primitive.NilObjectID, "x"))
		})
	}

	check("InboxActivity keeps the data verbatim", NewMessage_InboxActivity, TopicInboxActivity)
	check("InboxActivity_DirectMessage keeps the data verbatim", NewMessage_InboxActivity_DirectMessage, TopicInboxActivity_DirectMessage)
	check("InboxActivity_DirectMessage_MLS keeps the data verbatim", NewMessage_InboxActivity_DirectMessage_MLS, TopicInboxActivity_DirectMessage_MLS)
}

// TestNewMessage_RecordIDIsNeverSet confirms that no constructor fills RecordID
func TestNewMessage_RecordIDIsNeverSet(t *testing.T) {

	objectID := primitive.NewObjectID()

	messages := []Message{
		NewMessage_ChildUpdated(objectID),
		NewMessage_FollowingUpdated(objectID),
		NewMessage_ImportProgress(objectID),
		NewMessage_InboxActivity(objectID, "x"),
		NewMessage_InboxActivity_DirectMessage(objectID, "x"),
		NewMessage_InboxActivity_DirectMessage_MLS(objectID, "x"),
		NewMessage_Notification(objectID),
		NewMessage_NewsItem(objectID),
		NewMessage_DirectMessageSent(objectID),
		NewMessage_NewReplies(objectID),
		NewMessage_StreamSourceUpdated(objectID),
		NewMessage_Updated(objectID),
	}

	for _, message := range messages {
		require.True(t, message.RecordID.IsZero(), "topic %d sets RecordID", message.Topic)
		require.Equal(t, objectID, message.ObjectID)
	}
}

// FuzzNewMessage_InboxActivity checks that caller data is never altered by the three inbox constructors
func FuzzNewMessage_InboxActivity(f *testing.F) {

	f.Add([]byte("0123456789ab"), "https://example.com/activity/1")
	f.Add([]byte{}, "")
	f.Add([]byte("\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"), "data: injected\n\nevent: x")
	f.Add([]byte("short"), "\xff\xfe")

	f.Fuzz(func(t *testing.T, idBytes []byte, data string) {

		var objectID primitive.ObjectID
		copy(objectID[:], idBytes)

		require.Equal(t, Message{ObjectID: objectID, Topic: TopicInboxActivity, Data: data}, NewMessage_InboxActivity(objectID, data))
		require.Equal(t, Message{ObjectID: objectID, Topic: TopicInboxActivity_DirectMessage, Data: data}, NewMessage_InboxActivity_DirectMessage(objectID, data))
		require.Equal(t, Message{ObjectID: objectID, Topic: TopicInboxActivity_DirectMessage_MLS, Data: data}, NewMessage_InboxActivity_DirectMessage_MLS(objectID, data))

		// An ID-named event is always the 24 hex characters of the ID
		require.Len(t, NewMessage_Updated(objectID).Event, 24)
	})
}
