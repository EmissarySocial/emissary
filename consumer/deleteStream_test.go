package consumer

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// fakeStreamDeleter is a Stream service that holds at most one Stream, and records each call
type fakeStreamDeleter struct {
	stored    *model.Stream // the Stream that LoadByID finds, or nil for none
	loadErr   error         // returned by LoadByID in place of a result
	deleteErr error         // returned by Delete
	loaded    []primitive.ObjectID
	deleted   []primitive.ObjectID
	notes     []string
}

// LoadByID returns the stored Stream when its ID matches, and NotFound otherwise
func (fake *fakeStreamDeleter) LoadByID(_ data.Session, streamID primitive.ObjectID, result *model.Stream) error {

	fake.loaded = append(fake.loaded, streamID)

	if fake.loadErr != nil {
		return fake.loadErr
	}

	if (fake.stored == nil) || (fake.stored.StreamID != streamID) {
		return derp.NotFound("test", "No such Stream")
	}

	*result = *fake.stored
	return nil
}

// Delete records the Stream it was asked to delete
func (fake *fakeStreamDeleter) Delete(_ data.Session, stream *model.Stream, note string) error {

	fake.deleted = append(fake.deleted, stream.StreamID)
	fake.notes = append(fake.notes, note)
	return fake.deleteErr
}

// scheduledStream returns a Stream, and the task that the `schedule-delete` step queues for it
func scheduledStream() (model.Stream, queue.Task) {

	stream := model.NewStream()
	stream.StreamID = primitive.NewObjectID()
	stream.Label = "label-that-must-not-be-reported"

	task := queue.Task{
		Name: "DeleteStream",
		Arguments: mapof.Any{
			"hostname": "example.test",
			"streamId": stream.StreamID.Hex(),
		},
	}

	return stream, task
}

// TestDeleteStream_DeletesTheStream confirms that the task deletes the Stream it names, once,
// through Stream.Delete, which is what queues the Delete that followers are sent (BUG-259)
func TestDeleteStream_DeletesTheStream(t *testing.T) {

	stream, task := scheduledStream()
	fake := &fakeStreamDeleter{stored: &stream}

	result := deleteStream(fake, nil, task.Arguments)

	require.NoError(t, result.Error)
	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.Equal(t, []primitive.ObjectID{stream.StreamID}, fake.loaded)
	require.Equal(t, []primitive.ObjectID{stream.StreamID}, fake.deleted)
	require.Equal(t, []string{"Scheduled delete"}, fake.notes)
}

// TestDeleteStream_ArgumentsSurviveStorage confirms that the task still names its Stream after
// the queue has stored it as BSON for the length of the post's lifetime
func TestDeleteStream_ArgumentsSurviveStorage(t *testing.T) {

	stream, task := scheduledStream()
	fake := &fakeStreamDeleter{stored: &stream}

	encoded, err := bson.Marshal(task.Arguments)
	require.NoError(t, err)

	stored := mapof.Any{}
	require.NoError(t, bson.Unmarshal(encoded, &stored))

	result := deleteStream(fake, nil, stored)

	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.Equal(t, []primitive.ObjectID{stream.StreamID}, fake.deleted)
	require.Equal(t, "example.test", getHostnameFromArgs(stored), "the consumer routes on the stored hostname")
}

// TestDeleteStream_MalformedID confirms that a task which names no Stream fails at once, before
// anything is loaded, because a retry would fail the same way
func TestDeleteStream_MalformedID(t *testing.T) {

	for _, args := range []mapof.Any{nil, {}, {"streamId": ""}, {"streamId": "not-an-id"}, {"streamId": "62f8f1d4d7f1c8e6b4a1c2d"}, {"streamId": 42}} {

		fake := &fakeStreamDeleter{}
		result := deleteStream(fake, nil, args)

		require.Error(t, result.Error, "args %v", args)
		require.Equal(t, queue.ResultStatusFailure, result.Status, "args %v", args)
		require.Empty(t, fake.loaded, "args %v", args)
		require.Empty(t, fake.deleted, "args %v", args)
	}
}

// TestDeleteStream_MissingStream confirms that a Stream which is already gone ends the task
// successfully, so a post that its author deleted by hand is not retried or reported
func TestDeleteStream_MissingStream(t *testing.T) {

	_, task := scheduledStream()
	fake := &fakeStreamDeleter{}

	result := deleteStream(fake, nil, task.Arguments)

	require.NoError(t, result.Error)
	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.Len(t, fake.loaded, 1)
	require.Empty(t, fake.deleted)
}

// TestDeleteStream_LoadErrorIsRetried confirms that a Stream which cannot be read is tried again,
// and is not deleted on that attempt
func TestDeleteStream_LoadErrorIsRetried(t *testing.T) {

	stream, task := scheduledStream()
	fake := &fakeStreamDeleter{stored: &stream, loadErr: derp.Internal("test", "The database is unavailable")}

	result := deleteStream(fake, nil, task.Arguments)

	require.Error(t, result.Error)
	require.Equal(t, queue.ResultStatusError, result.Status)
	require.Empty(t, fake.deleted)
}

// TestDeleteStream_DeleteErrorNamesTheStream confirms that a failed delete is retried, and that
// its error names the Stream by ID and never carries the Stream itself
func TestDeleteStream_DeleteErrorNamesTheStream(t *testing.T) {

	stream, task := scheduledStream()
	fake := &fakeStreamDeleter{stored: &stream, deleteErr: derp.Internal("test", "The database is unavailable")}

	result := deleteStream(fake, nil, task.Arguments)

	require.Error(t, result.Error)
	require.Equal(t, queue.ResultStatusError, result.Status, "a failed delete may succeed later")
	secretcheck.RequireAbsent(t, result.Error, stream.Label)

	found, err := secretcheck.Find(result.Error, stream.StreamID.Hex())
	require.NoError(t, err)
	require.NotEmpty(t, found, "the error names the Stream by its ID")
}

// TestDeleteStream_IsRegistered confirms that the task reaches a handler.  A name that falls
// through the switch returns Ignored, and the post is never deleted.
func TestDeleteStream_IsRegistered(t *testing.T) {

	_, task := scheduledStream()

	result := New(unresolvableFactory{}).Run(task)

	require.NotEqual(t, queue.ResultStatusIgnored, result.Status, "the task reaches no handler")
	require.Equal(t, queue.ResultStatusError, result.Status, "an unknown hostname may become known later")
}

// TestDeleteStream_RequiresAHostname confirms that a task with no hostname fails for good, because
// the consumer cannot find the domain that holds the Stream (BUG-006001)
func TestDeleteStream_RequiresAHostname(t *testing.T) {

	_, task := scheduledStream()
	delete(task.Arguments, "hostname")

	result := New(unresolvableFactory{}).Run(task)

	require.Equal(t, queue.ResultStatusFailure, result.Status)
}

// TestDeleteStream_Priority confirms that the task is given a priority that keeps it in the
// database, where a restart during the post's lifetime cannot lose it
func TestDeleteStream_Priority(t *testing.T) {

	_, task := scheduledStream()
	task.Priority = -1

	require.NoError(t, PreProcessor(&task))

	// RULE: Assert the EXACT value.  A name that matches no case leaves Priority at the -1 sentinel.
	require.Equal(t, 512, task.Priority)
}
