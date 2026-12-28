package consumer

import (
	"math"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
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

// hndWatch attaches a realtime client to the broker and waits until the broker holds it
func hndWatch(broker *realtime.Broker, objectID primitive.ObjectID, topic int) *realtime.Client {

	client := realtime.NewClient(nil, objectID, topic)
	broker.AddClient <- client

	// The broker takes the second client only once it has finished storing the first
	broker.AddClient <- realtime.NewClient(nil, primitive.NewObjectID(), realtime.TopicAll)

	return client
}

// hndReceived returns every message waiting on a realtime client
func hndReceived(client *realtime.Client) []realtime.Message {

	result := make([]realtime.Message, 0)

	for {
		select {
		case message := <-client.WriteChannel:
			result = append(result, message)
		default:
			return result
		}
	}
}

// TestPublishRealtimeMessage_Delivers confirms that a task reaches the browsers watching its object and topic
func TestPublishRealtimeMessage_Delivers(t *testing.T) {

	server := hndNewServer(t, "example.com")
	broker := server.factory.RealtimeBroker()

	objectID := primitive.NewObjectID()
	recordID := primitive.NewObjectID()

	watchingTopic := hndWatch(broker, objectID, realtime.TopicInboxActivity)
	watchingAll := hndWatch(broker, objectID, realtime.TopicAll)
	watchingOtherTopic := hndWatch(broker, objectID, realtime.TopicUpdated)
	watchingOtherObject := hndWatch(broker, primitive.NewObjectID(), realtime.TopicAll)

	result := PublishRealtimeMessage(server.factory, mapof.Any{
		"objectId": objectID.Hex(),
		"topic":    realtime.TopicInboxActivity,
		"data":     "https://example.com/activity/1",
		"recordId": recordID.Hex(),
	})

	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.NoError(t, result.Error)

	expected := []realtime.Message{{
		ObjectID: objectID,
		RecordID: recordID,
		Topic:    realtime.TopicInboxActivity,
		Event:    "",
		Data:     "https://example.com/activity/1",
	}}

	require.Equal(t, expected, hndReceived(watchingTopic))
	require.Equal(t, expected, hndReceived(watchingAll))
	require.Empty(t, hndReceived(watchingOtherTopic))
	require.Empty(t, hndReceived(watchingOtherObject))
}

// TestPublishRealtimeMessage_ArgumentShapes pins how the task reads a topic and a record ID in other shapes
func TestPublishRealtimeMessage_ArgumentShapes(t *testing.T) {

	server := hndNewServer(t, "example.com")
	broker := server.factory.RealtimeBroker()
	objectID := primitive.NewObjectID()
	client := hndWatch(broker, objectID, realtime.TopicAll)

	// check runs one task that succeeds, and compares the one message it delivers
	check := func(name string, args mapof.Any, expected realtime.Message) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			args["objectId"] = objectID.Hex()
			result := PublishRealtimeMessage(server.factory, args)
			require.Equal(t, queue.ResultStatusSuccess, result.Status, result.Error)
			require.Equal(t, []realtime.Message{expected}, hndReceived(client))
		})
	}

	updated := realtime.Message{ObjectID: objectID, Topic: realtime.TopicUpdated, Event: objectID.Hex(), Data: "updated"}

	check("a topic stored as a string, as a task read back from storage may hold", mapof.Any{"topic": "1"}, updated)
	check("a topic stored as a float", mapof.Any{"topic": float64(1)}, updated)
	check("a topic stored as an int64", mapof.Any{"topic": int64(1)}, updated)
	check("data is dropped by a topic with a fixed payload", mapof.Any{"topic": 1, "data": "ignored"}, updated)
	check("an invalid record ID is read as none", mapof.Any{"topic": 1, "recordId": "not-an-id"}, updated)

	notification := realtime.Message{ObjectID: objectID, Topic: realtime.TopicNotification, Event: "", Data: "notification"}
	check("a notification nudge", mapof.Any{"topic": realtime.TopicNotification}, notification)
}

// TestPublishRealtimeMessage_Failures confirms that a task with unusable arguments fails for good and delivers nothing
func TestPublishRealtimeMessage_Failures(t *testing.T) {

	objectID := primitive.NewObjectID()

	// check runs one task with a nil Factory, which proves the broker is never reached
	check := func(name string, args mapof.Any, expectedMessage string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			result := PublishRealtimeMessage(nil, args)
			require.Equal(t, queue.ResultStatusFailure, result.Status)
			require.Equal(t, expectedMessage, derp.Message(result.Error))
		})
	}

	check("nil arguments", nil, "Invalid 'objectId' argument")
	check("no objectId", mapof.Any{"topic": 1}, "Invalid 'objectId' argument")
	check("an empty objectId", mapof.Any{"objectId": "", "topic": 1}, "Invalid 'objectId' argument")
	check("an objectId that is too short", mapof.Any{"objectId": "abc123", "topic": 1}, "Invalid 'objectId' argument")
	check("an objectId that is too long", mapof.Any{"objectId": objectID.Hex() + "00", "topic": 1}, "Invalid 'objectId' argument")
	check("an objectId that is not hex", mapof.Any{"objectId": "zzzzzzzzzzzzzzzzzzzzzzzz", "topic": 1}, "Invalid 'objectId' argument")
	check("an objectId that is not UTF-8", mapof.Any{"objectId": "\xff\xfe", "topic": 1}, "Invalid 'objectId' argument")

	check("no topic, which reads as the TopicAll filter", mapof.Any{"objectId": objectID.Hex()}, "Invalid 'topic' argument")
	check("a topic that is not a number", mapof.Any{"objectId": objectID.Hex(), "topic": "updated"}, "Invalid 'topic' argument")
	check("a negative topic", mapof.Any{"objectId": objectID.Hex(), "topic": -1}, "Invalid 'topic' argument")
	check("a topic past the last one", mapof.Any{"objectId": objectID.Hex(), "topic": 13}, "Invalid 'topic' argument")
	check("the largest topic", mapof.Any{"objectId": objectID.Hex(), "topic": math.MaxInt}, "Invalid 'topic' argument")
}

// TestMessageForTopic_EveryTopicIsCovered confirms that topics 1 through 12 are all publishable, and no others
func TestMessageForTopic_EveryTopicIsCovered(t *testing.T) {

	objectID := primitive.NewObjectID()

	for topic := -2; topic <= 20; topic++ {
		message, err := messageForTopic(topic, objectID, "data")

		if (topic >= 1) && (topic <= 12) {
			require.NoError(t, err, "topic %d", topic)
			require.Equal(t, topic, message.Topic)
			continue
		}

		require.Error(t, err, "topic %d", topic)
		require.Equal(t, realtime.Message{}, message, "topic %d", topic)
		require.Equal(t, "Unrecognized realtime topic", derp.Message(err))
	}
}

// TestParseRecordID_OtherShapes confirms that every unusable record ID reads as the zero ID
func TestParseRecordID_OtherShapes(t *testing.T) {

	recordID := primitive.NewObjectID()

	require.Equal(t, primitive.NilObjectID, parseRecordID(nil))
	require.Equal(t, primitive.NilObjectID, parseRecordID(mapof.Any{"recordId": ""}))
	require.Equal(t, primitive.NilObjectID, parseRecordID(mapof.Any{"recordId": 42}))
	require.Equal(t, primitive.NilObjectID, parseRecordID(mapof.Any{"recordId": recordID.Hex() + " "}))
	require.Equal(t, primitive.NilObjectID, parseRecordID(mapof.Any{"recordId": "\xff"}))
	require.Equal(t, recordID, parseRecordID(mapof.Any{"recordId": recordID}), "an ObjectID value reads as its hex string")
	require.Equal(t, recordID, parseRecordID(mapof.Any{"recordId": strings.ToUpper(recordID.Hex())}))
	require.Equal(t, primitive.NilObjectID, parseRecordID(mapof.Any{"recordId": "000000000000000000000000"}))
}

// FuzzPublishRealtimeMessage confirms that no arguments panic, and that a refused task is a Failure
func FuzzPublishRealtimeMessage(f *testing.F) {

	f.Add("", 0, "", "")
	f.Add("5f7c1e2a9b3d4c0012345678", 1, "", "")
	f.Add("5f7c1e2a9b3d4c0012345678", 5, "payload", "5f7c1e2a9b3d4c0012345679")
	f.Add("5f7c1e2a9b3d4c0012345678", 99, "", "not-an-id")
	f.Add("not-an-id", 1, "", "")
	f.Add("\xff\xfe", -1, "\x00", "\xff")

	server := hndNewServer(f, "example.com")

	f.Fuzz(func(t *testing.T, objectID string, topic int, data string, recordID string) {

		// RULE: This topic sleeps for two seconds before it is delivered
		if topic == realtime.TopicNewReplies {
			t.Skip()
		}

		result := PublishRealtimeMessage(server.factory, mapof.Any{"objectId": objectID, "topic": topic, "data": data, "recordId": recordID})

		_, objectErr := primitive.ObjectIDFromHex(objectID)
		isValid := (objectErr == nil) && (topic >= 1) && (topic <= 12)

		if isValid {
			require.Equal(t, queue.ResultStatusSuccess, result.Status)
			return
		}

		require.Equal(t, queue.ResultStatusFailure, result.Status)
		require.Error(t, result.Error)
	})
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
