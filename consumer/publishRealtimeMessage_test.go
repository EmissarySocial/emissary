package consumer

import (
	"testing"

	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestMessageForTopic pins each topic's event-name and payload conventions
// (mirroring realtime/message.go) so a constructor change that would silently
// break subscribed templates is caught here.
func TestMessageForTopic(t *testing.T) {

	objectID := primitive.NewObjectID()

	// test asserts one topic's conversion: the expected event name and payload,
	// with the ObjectID and topic checked identically for every case.
	test := func(topic int, wantEvent string, wantData string) {
		t.Helper()

		message, err := messageForTopic(topic, objectID, "payload")
		require.NoError(t, err, "topic %d", topic)
		require.Equal(t, objectID, message.ObjectID, "topic %d", topic)
		require.Equal(t, topic, message.Topic, "topic %d", topic)
		require.Equal(t, wantEvent, message.Event, "topic %d", topic)
		require.Equal(t, wantData, message.Data, "topic %d", topic)
	}

	hex := objectID.Hex()

	// Object-scoped topics publish under the object's hex ID with a fixed payload
	test(realtime.TopicUpdated, hex, "updated")
	test(realtime.TopicChildUpdated, hex, "child updated")
	test(realtime.TopicNewReplies, hex, "new replies")
	test(realtime.TopicImportProgress, hex, "import progress")
	test(realtime.TopicFollowingUpdated, hex, "following updated")
	test(realtime.TopicStreamSourceUpdated, hex, "stream source updated")

	// Default-event topics publish as "message"; inbox topics carry the data argument
	test(realtime.TopicInboxActivity, "", "payload")
	test(realtime.TopicInboxActivity_DirectMessage, "", "payload")
	test(realtime.TopicInboxActivity_DirectMessage_MLS, "", "payload")
	test(realtime.TopicNotification, "", "notification")

	// The home-timeline topic has its own event name, so browser listeners ignore it
	test(realtime.TopicNewsItem, "news-item", "news item")
	test(realtime.TopicDirectMessageSent, "direct-message-sent", "direct message sent")
}

// TestParseRecordID verifies the optional record ID is read when valid and zero otherwise
func TestParseRecordID(t *testing.T) {

	recordID := primitive.NewObjectID()

	require.Equal(t, recordID, parseRecordID(mapof.Any{"recordId": recordID.Hex()}))
	require.Equal(t, primitive.NilObjectID, parseRecordID(mapof.Any{}))
	require.Equal(t, primitive.NilObjectID, parseRecordID(mapof.Any{"recordId": "not-an-id"}))
}

// TestMessageForTopic_Unrecognized verifies that a filter-only or unknown topic errors instead of publishing
func TestMessageForTopic_Unrecognized(t *testing.T) {

	// TopicAll is a subscription filter, not a publishable topic — and any
	// unknown value must error rather than deliver a zero message.
	_, err := messageForTopic(realtime.TopicAll, primitive.NewObjectID(), "")
	require.Error(t, err)

	_, err = messageForTopic(999, primitive.NewObjectID(), "")
	require.Error(t, err)
}

// TestPublishRealtimeMessage_ErrorsOmitPayload confirms a refused task names its arguments without carrying the message body
func TestPublishRealtimeMessage_ErrorsOmitPayload(t *testing.T) {

	const payload = "private-direct-message-body"

	badObjectID := PublishRealtimeMessage(&service.Factory{}, mapof.Any{"objectId": "not-an-id", "topic": realtime.TopicInboxActivity, "data": payload})
	require.Error(t, badObjectID.Error)
	secretcheck.RequireAbsent(t, badObjectID.Error, payload)

	badTopic := PublishRealtimeMessage(&service.Factory{}, mapof.Any{"objectId": primitive.NewObjectID().Hex(), "topic": -1, "data": payload})
	require.Error(t, badTopic.Error)
	secretcheck.RequireAbsent(t, badTopic.Error, payload)
}
