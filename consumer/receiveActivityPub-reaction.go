package consumer

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ReceiveActivityPubReaction loads the post named by a Like, Dislike, or Announce that the inbox
// accepted without it, and adds that post to the follower's newsfeed.
func ReceiveActivityPubReaction(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {

	const location = "consumer.ReceiveActivityPubReaction"

	// Collect arguments
	url := args.GetString("url")
	originType := args.GetString("originType")
	userID, err := primitive.ObjectIDFromHex(args.GetString("userId"))

	if err != nil {
		return queue.Failure(derp.Wrap(err, location, "Invalid 'userId' argument", args.GetString("userId")))
	}

	if url == "" {
		return queue.Failure(derp.Internal(location, "Missing 'url' argument", "userId: "+userID.Hex()))
	}

	// Load the Following that the reaction arrived through
	followingService := factory.Following()
	following := model.NewFollowing()

	if err := followingService.LoadByToken(session, userID, args.GetString("followingId"), &following); err != nil {

		// RULE: A Following removed since the delivery has no newsfeed left to fill
		if derp.IsNotFound(err) {
			log.Debug().Str("loc", location).Str("url", url).Msg("Following no longer exists; dropping reaction")
			return queue.Success()
		}

		return queue.Error(derp.Wrap(err, location, "Loading Following", "userId: "+userID.Hex()))
	}

	// Load the post. WRITEONLY skips the failure memo, which still remembers the inbox's own attempt.
	document, err := factory.ActivityStream().UserClient(userID).Load(url, ascache.WithWriteOnly())

	if err != nil {
		return reactionLoadResult(derp.Wrap(err, location, "Loading ActivityStream document", url))
	}

	// Add the post to the newsfeed. SaveNewsItem collapses duplicates, so a second run adds nothing.
	if err := followingService.SaveNewsItem(session, &following, document, originType); err != nil {
		return queue.Error(derp.Wrap(err, location, "Saving news item", "userId: "+userID.Hex(), url))
	}

	// The boost has landed
	return queue.Success()
}

// reactionLoadResult decides what a failed load of a reacted-to post means for the task: retry
// while the post's server may recover, and end quietly once it has given a final answer.
func reactionLoadResult(err error) queue.Result {

	const location = "consumer.reactionLoadResult"

	// RULE: A 429 is a 4xx too, so it is rescheduled before anything reads it as permanent
	if isTooMany, _ := derp.IsTooManyRequests(err); isTooMany {
		return requeue(err)
	}

	// RULE: A refusal, or a 2xx that is not ActivityPub, is final. Success, because Failure reports.
	if derp.IsClientError(err) || answeredWithoutActor(err) {
		log.Debug().Str("loc", location).Int("code", derp.ErrorCode(err)).Msg("Reacted-to post cannot be loaded; dropping reaction")
		return queue.Success()
	}

	// Anything else may recover, so the queue retries it and reports only if every retry fails
	return queue.Error(err)
}
