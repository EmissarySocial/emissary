package consumer

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// streamDeleter is the part of the Stream service that a scheduled delete uses
type streamDeleter interface {
	LoadByID(session data.Session, streamID primitive.ObjectID, result *model.Stream) error
	Delete(session data.Session, stream *model.Stream, note string) error
}

// DeleteStream is a scheduled job to delete a Stream after a certain period of time.
func DeleteStream(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {
	return deleteStream(factory.Stream(), session, args)
}

// deleteStream deletes the Stream that the task names.  The delete queues the outbox task,
// which is what tells followers that the Stream is gone.
func deleteStream(streamService streamDeleter, session data.Session, args mapof.Any) queue.Result {

	const location = "consumer.deleteStream"

	// Locate the StreamID parameter
	token := args.GetString("streamId")
	streamID, err := primitive.ObjectIDFromHex(token)

	if err != nil {
		return queue.Failure(derp.Wrap(err, location, "Invalid StreamID", token))
	}

	// Try to load the Stream from the database
	stream := model.NewStream()

	if err := streamService.LoadByID(session, streamID, &stream); err != nil {

		if derp.IsNotFound(err) {
			return queue.Success()
		}

		return queue.Error(derp.Wrap(err, location, "Loading stream", token))
	}

	// Delete the Stream
	if err := streamService.Delete(session, &stream, "Scheduled delete"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting stream", token))
	}

	// Woot.
	return queue.Success()
}
