package consumer

import (
	"context"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SyncStarterPacks queues a sync of every StarterPack on one Domain
func SyncStarterPacks(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {

	// Queue one sync task per StarterPack
	if err := factory.StarterPack().QueueSyncAll(session); err != nil {
		return queue.Error(derp.Wrap(err, "consumer.SyncStarterPacks", "Queuing StarterPack syncs"))
	}

	// See you tomorrow
	return queue.Success()
}

// SyncStarterPack copies one StarterPack from its remote Collection, using a plain database session
func SyncStarterPack(factory *service.Factory, args mapof.Any) queue.Result {

	const location = "consumer.SyncStarterPack"

	// RULE: A malformed ID can never succeed, so the task fails for good
	starterPackID, err := primitive.ObjectIDFromHex(args.GetString("starterPackId"))

	if err != nil {
		return queue.Failure(derp.Wrap(err, location, "Invalid 'starterPackId' argument", args.GetString("starterPackId")))
	}

	// Open a plain session, deliberately NOT a transaction, because loading every
	// account can outlast MongoDB's 60-second transaction limit
	session, err := factory.Server().Session(context.Background())

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Opening database session"))
	}

	defer session.Close()

	// RULE: A StarterPack deleted since this was queued needs nothing
	starterPack := model.NewStarterPack()

	if err := factory.StarterPack().LoadByID(session, starterPackID, &starterPack); err != nil {

		if derp.IsNotFound(err) {
			return queue.Success()
		}

		return queue.Error(derp.Wrap(err, location, "Loading StarterPack", starterPackID))
	}

	// Remote failures are written onto the record, so only a database failure reaches here
	if err := factory.StarterPack().Sync(session, &starterPack); err != nil {
		return queue.Error(derp.Wrap(err, location, "Syncing StarterPack", starterPackID))
	}

	// Fresh as a daisy
	return queue.Success()
}

// FollowStarterPackAccount makes one User follow one account from a StarterPack
func FollowStarterPackAccount(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {

	const location = "consumer.FollowStarterPackAccount"

	// RULE: Malformed arguments can never succeed, so the task fails for good
	userID, actorID, err := followStarterPackAccountArgs(args)

	if err != nil {
		return queue.Failure(derp.Wrap(err, location, "Invalid arguments"))
	}

	// Follow the account.  Following one twice changes nothing.
	if _, err := factory.Following().Follow(session, userID, actorID); err != nil {

		// RULE: A refusal (a block, or an account that is gone) will never succeed, and is not worth reporting
		if derp.IsClientError(err) && !isTooManyRequests(err) {
			log.Debug().Str("location", location).Str("actorId", actorID).Msg("Skipping account that cannot be followed")
			return queue.Success()
		}

		return requeue(derp.Wrap(err, location, "Following account", actorID))
	}

	// One more friend
	return queue.Success()
}

// followStarterPackAccountArgs reads the User and the account to follow from a task's arguments
func followStarterPackAccountArgs(args mapof.Any) (primitive.ObjectID, string, error) {

	const location = "consumer.followStarterPackAccountArgs"

	// RULE: The User must be a real ObjectID
	userID, err := primitive.ObjectIDFromHex(args.GetString("userId"))

	if err != nil {
		return primitive.NilObjectID, "", derp.BadRequest(location, "Invalid 'userId' argument", args.GetString("userId"))
	}

	// RULE: There must be an account to follow
	actorID := args.GetString("actorId")

	if actorID == "" {
		return primitive.NilObjectID, "", derp.BadRequest(location, "Missing 'actorId' argument")
	}

	// Who, and whom
	return userID, actorID, nil
}

// isTooManyRequests returns TRUE if the error is an HTTP 429, which is worth retrying
func isTooManyRequests(err error) bool {
	tooMany, _ := derp.IsTooManyRequests(err)
	return tooMany
}
