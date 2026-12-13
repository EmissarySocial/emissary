package consumer

import (
	"context"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SearchIndexUser adds, updates, or removes one User's search record
func SearchIndexUser(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {
	return searchIndexObject(args, "userId", "consumer.SearchIndexUser", func(userID primitive.ObjectID) error {
		return factory.SearchResult().IndexUser(session, userID)
	})
}

// SearchIndexStream adds, updates, or removes one Stream's search record
func SearchIndexStream(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {
	return searchIndexObject(args, "streamId", "consumer.SearchIndexStream", func(streamID primitive.ObjectID) error {
		return factory.SearchResult().IndexStream(session, streamID)
	})
}

// SearchIndexRemove removes every search record for one User or Stream
func SearchIndexRemove(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {
	return searchIndexObject(args, "objectId", "consumer.SearchIndexRemove", func(objectID primitive.ObjectID) error {
		return factory.SearchResult().DeleteByObjectID(session, objectID)
	})
}

// SearchIndexUserStreams re-indexes every Stream that one User authors, or once authored.
//
// RULE: It runs through WithFactory, NOT WithSession, because a prolific author's Streams
// can outlast MongoDB's 60-second transaction limit.
func SearchIndexUserStreams(factory *service.Factory, args mapof.Any) queue.Result {

	const location = "consumer.SearchIndexUserStreams"

	return withPlainSession(factory, location, func(session data.Session) queue.Result {
		return searchIndexObject(args, "userId", location, func(userID primitive.ObjectID) error {
			return factory.SearchResult().IndexUserStreams(session, userID)
		})
	})
}

// SearchIndexRebuild runs one batch of a search index rebuild, and queues the next.
//
// RULE: It runs through WithFactory, NOT WithSession.  Each batch is safe to repeat, and its
// progress travels in the next task's arguments, not in a transaction.
func SearchIndexRebuild(factory *service.Factory, args mapof.Any) queue.Result {

	const location = "consumer.SearchIndexRebuild"

	return withPlainSession(factory, location, func(session data.Session) queue.Result {

		// RULE: A failed batch has already recorded the failure for the admin, and the
		// admin restarts the rebuild, so a retry here would only report it twice
		if err := factory.SearchResult().Rebuild(session, args); err != nil {
			return queue.Failure(derp.Wrap(err, location, "Rebuilding search index"))
		}

		return queue.Success()
	})
}

// searchIndexObject reads one ObjectID argument and passes it to the provided index function
func searchIndexObject(args mapof.Any, argumentName string, location string, index func(primitive.ObjectID) error) queue.Result {

	objectID, err := primitive.ObjectIDFromHex(args.GetString(argumentName))

	if err != nil {
		// No retry can repair a malformed identifier
		return queue.Failure(derp.Wrap(err, location, "Invalid argument", argumentName))
	}

	if err := index(objectID); err != nil {
		return queue.Error(derp.Wrap(err, location, "Updating search index", objectID))
	}

	// Indexed, or un-indexed, as the case may be
	return queue.Success()
}

// withPlainSession runs the handler with a database session that is not a transaction
func withPlainSession(factory *service.Factory, location string, handler func(data.Session) queue.Result) queue.Result {

	session, err := factory.Server().Session(context.Background())

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Opening database session"))
	}

	defer session.Close()

	return handler(session)
}
