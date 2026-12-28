package queries

import (
	"context"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/realtime"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	mongodb "github.com/benpate/data-mongo"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// TestWatchStreams_SendsUpdatedAndChildUpdated pins the two messages a changed Stream produces
func TestWatchStreams_SendsUpdatedAndChildUpdated(t *testing.T) {

	database := newWatchTestDatabase(t)
	streamID := primitive.NewObjectID()
	parentID := primitive.NewObjectID()

	messages := startMessageWatcher(t, database, WatchStreams)

	first := awaitMessage(t, messages, func() {
		upsertRecord(t, database, "Stream", streamID, bson.M{"parentId": parentID})
	})

	require.Equal(t, realtime.NewMessage_Updated(streamID), first)

	childUpdated := realtime.NewMessage_ChildUpdated(parentID)
	childUpdated.RecordID = streamID
	require.Equal(t, childUpdated, nextMessage(t, messages), "the parent's message names the child that changed")
}

// TestWatchStreams_SkipsUnusableRecords pins that zero and undecodable Streams send nothing
func TestWatchStreams_SkipsUnusableRecords(t *testing.T) {

	database := newWatchTestDatabase(t)
	streamID := primitive.NewObjectID()
	parentID := primitive.NewObjectID()

	messages := startMessageWatcher(t, database, WatchStreams)

	first := awaitMessage(t, messages, func() {

		// A zero StreamID, then a parentId that is not an ObjectID
		upsertRecord(t, database, "Stream", primitive.NilObjectID, bson.M{"parentId": parentID})
		upsertRecord(t, database, "Stream", primitive.NewObjectID(), bson.M{"parentId": "not-an-objectid"})

		// ...and finally, a Stream that works
		upsertRecord(t, database, "Stream", streamID, bson.M{"parentId": parentID})
	})

	require.Equal(t, realtime.NewMessage_Updated(streamID), first)
}

// TestWatchStreams_TopLevelStreamTellsNoParent sends no parent message for a Stream with no parent
func TestWatchStreams_TopLevelStreamTellsNoParent(t *testing.T) {

	database := newWatchTestDatabase(t)
	topLevelID := primitive.NewObjectID()
	childID := primitive.NewObjectID()
	parentID := primitive.NewObjectID()

	messages := startMessageWatcher(t, database, WatchStreams)

	first := awaitMessage(t, messages, func() {
		upsertRecord(t, database, "Stream", topLevelID, bson.M{"label": "top level"})
		upsertRecord(t, database, "Stream", childID, bson.M{"parentId": parentID})
	})

	// The top-level Stream's own update comes next to the child's, with nothing for the zero ID between
	require.Equal(t, realtime.NewMessage_Updated(topLevelID), first)
	require.Equal(t, realtime.NewMessage_Updated(childID), nextMessage(t, messages), "no message for the zero ID")
}

// TestSendMessage pins that a send either delivers or gives up when canceled, never hangs
func TestSendMessage(t *testing.T) {

	message := realtime.NewMessage_Updated(primitive.NewObjectID())

	t.Run("Delivers", func(t *testing.T) {
		result := make(chan realtime.Message, 1)

		sendMessage(context.Background(), result, message)

		require.Equal(t, message, <-result)
	})

	t.Run("GivesUpWhenCanceled", func(t *testing.T) {
		result := make(chan realtime.Message) // nobody ever reads this
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		requireReturns(t, func() { sendMessage(ctx, result, message) })
	})
}

/******************************************
 * Test Helpers
 ******************************************/

// messageWatcher is the signature shared by WatchStreams, WatchUsers, and WatchImports
type messageWatcher func(context.Context, data.Server, chan<- realtime.Message)

// startMessageWatcher runs a realtime watcher until the test ends, and returns its messages
func startMessageWatcher(t *testing.T, database *mongo.Database, watch messageWatcher) <-chan realtime.Message {

	t.Helper()

	messages := make(chan realtime.Message, 100)
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})

	go func() {
		defer close(finished)
		watch(ctx, mongodb.NewServer(database), messages)
	}()

	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
			t.Error("watcher did not stop after its context was canceled")
		}
	})

	return messages
}

// awaitMessage calls write until the watcher sends a message, and returns that message.  Writing
// repeatedly covers the moments before the stream opens, when a single write would be missed.
func awaitMessage(t *testing.T, messages <-chan realtime.Message, write func()) realtime.Message {

	t.Helper()

	for deadline := time.Now().Add(watchTestTimeout); time.Now().Before(deadline); {

		write()

		select {
		case result := <-messages:
			return result
		case <-time.After(250 * time.Millisecond):
		}
	}

	t.Fatal("no message was sent")
	return realtime.Message{}
}

// nextMessage returns the next message sent
func nextMessage(t *testing.T, messages <-chan realtime.Message) realtime.Message {

	t.Helper()

	select {
	case result := <-messages:
		return result
	case <-time.After(watchTestTimeout):
		t.Fatal("no message was sent")
		return realtime.Message{}
	}
}

// upsertRecord replaces (or inserts) one document, which always produces an event with a document
func upsertRecord(t *testing.T, database *mongo.Database, collection string, recordID primitive.ObjectID, fields bson.M) {

	t.Helper()

	fields["_id"] = recordID
	fields["updated"] = time.Now().UnixNano()

	_, err := database.Collection(collection).ReplaceOne(context.Background(), bson.M{"_id": recordID}, fields, options.Replace().SetUpsert(true))
	require.Nil(t, err)
}

// insertRecordWithStringID inserts a document whose `_id` cannot be decoded into an ObjectID.
// The driver decodes a 24-character hex string as an ObjectID, so this one is neither.
func insertRecordWithStringID(t *testing.T, database *mongo.Database, collection string) {

	t.Helper()

	_, err := database.Collection(collection).InsertOne(context.Background(), bson.M{"_id": "not-an-objectid-" + primitive.NewObjectID().Hex()})
	require.Nil(t, err)
}

// TestWatchStreams_MissingParentAddressesTheZeroID pins that a Stream with no parent still sends both messages
func TestWatchStreams_MissingParentAddressesTheZeroID(t *testing.T) {

	database := newWatchTestDatabase(t)
	streamID := primitive.NewObjectID()

	messages := startMessageWatcher(t, database, WatchStreams)

	first := awaitMessage(t, messages, func() {
		upsertRecord(t, database, "Stream", streamID, bson.M{"token": "top-level"})
	})

	require.Equal(t, realtime.Message{
		ObjectID: streamID,
		Topic:    realtime.TopicUpdated,
		Event:    streamID.Hex(),
		Data:     "updated",
	}, first)

	// Looks wrong: a top-level Stream announces a changed child to the zero ObjectID
	require.Equal(t, realtime.Message{
		ObjectID: primitive.NilObjectID,
		RecordID: streamID,
		Topic:    realtime.TopicChildUpdated,
		Event:    "000000000000000000000000",
		Data:     "child updated",
	}, nextMessage(t, messages))
}

// TestWatchStreams_IgnoresOtherCollections pins that only the Stream collection is watched
func TestWatchStreams_IgnoresOtherCollections(t *testing.T) {

	database := newWatchTestDatabase(t)
	streamID := primitive.NewObjectID()
	parentID := primitive.NewObjectID()

	messages := startMessageWatcher(t, database, WatchStreams)

	first := awaitMessage(t, messages, func() {
		upsertRecord(t, database, "User", primitive.NewObjectID(), bson.M{"parentId": parentID})
		upsertRecord(t, database, "StreamDraft", primitive.NewObjectID(), bson.M{"parentId": parentID})
		upsertRecord(t, database, "Stream", streamID, bson.M{"parentId": parentID})
	})

	require.Equal(t, streamID, first.ObjectID)
}

// TestWatchStreams_SkipsRecordsWithAStringID pins that a Stream whose _id is not an ObjectID sends nothing
func TestWatchStreams_SkipsRecordsWithAStringID(t *testing.T) {

	database := newWatchTestDatabase(t)
	streamID := primitive.NewObjectID()
	parentID := primitive.NewObjectID()

	messages := startMessageWatcher(t, database, WatchStreams)

	first := awaitMessage(t, messages, func() {
		insertRecordWithStringID(t, database, "Stream")
		upsertRecord(t, database, "Stream", streamID, bson.M{"parentId": parentID})
	})

	require.Equal(t, realtime.NewMessage_Updated(streamID), first)
}

// TestWatchStreams_StopsWhenNobodyReads pins that a watcher blocked on a full channel still stops on cancel
func TestWatchStreams_StopsWhenNobodyReads(t *testing.T) {

	database := newWatchTestDatabase(t)

	// An unbuffered channel that is never read blocks the first send
	messages := make(chan realtime.Message)
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})

	go func() {
		defer close(finished)
		WatchStreams(ctx, mongodb.NewServer(database), messages)
	}()

	// Write for long enough that the watcher has opened and is stuck in a send
	for range 8 {
		upsertRecord(t, database, "Stream", primitive.NewObjectID(), bson.M{"parentId": primitive.NewObjectID()})
		time.Sleep(250 * time.Millisecond)
	}

	cancel()

	select {
	case <-finished:
	case <-time.After(watchTestTimeout):
		t.Fatal("the watcher did not stop after its context was canceled")
	}
}

// TestWatchStreams_UnusableServer pins that a server with no change streams ends the watcher at once
func TestWatchStreams_UnusableServer(t *testing.T) {

	messages := make(chan realtime.Message, 1)

	// A server whose session cannot open, then one that is not MongoDB
	requireReturns(t, func() { WatchStreams(context.Background(), failingServer{}, messages) })
	requireReturns(t, func() { WatchStreams(context.Background(), mockdb.New(), messages) })

	require.Empty(t, messages)
}

// TestSendMessage_Edges pins the remaining ways a send can end
func TestSendMessage_Edges(t *testing.T) {

	message := realtime.NewMessage_Updated(primitive.NewObjectID())

	t.Run("a nil channel gives up when canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		requireReturns(t, func() { sendMessage(ctx, nil, message) })
	})

	t.Run("a full channel gives up when the deadline passes", func(t *testing.T) {
		result := make(chan realtime.Message, 1)
		result <- realtime.NewMessage_Notification(primitive.NewObjectID())

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()

		requireReturns(t, func() { sendMessage(ctx, result, message) })
		require.Len(t, result, 1, "the undelivered message is dropped")
	})

	t.Run("a blocked send is delivered once a reader arrives", func(t *testing.T) {
		result := make(chan realtime.Message)
		finished := make(chan struct{})

		go func() {
			defer close(finished)
			sendMessage(context.Background(), result, message)
		}()

		require.Equal(t, message, <-result)
		<-finished
	})

	t.Run("the zero message is delivered like any other", func(t *testing.T) {
		result := make(chan realtime.Message, 1)

		sendMessage(context.Background(), result, realtime.Message{})

		require.Equal(t, realtime.Message{}, <-result)
	})
}
