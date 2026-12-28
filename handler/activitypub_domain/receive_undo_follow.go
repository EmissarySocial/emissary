package activitypub_domain

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// init registers the handler for inbound Undo/Follow activities
func init() {

	// RULE: Only an Undo takes back a Follow. A Delete may arrive unsigned, so its actor is
	// unverified, and a Delete/Follow would let anyone remove any follower (BUG-006021)
	inboxRouter.Add(vocab.ActivityTypeUndo, vocab.ActivityTypeFollow, undoFollow)
}

// undoFollow handles an inbound "Undo/Follow" activity, which a remote user sends
// to unfollow the site search actor.
func undoFollow(context Context, activity streams.Document) error {

	const location = "handler.activitypub_domain.undoFollow"

	// Try to load the existing follower record
	followerService := context.factory.Follower()
	follower := model.NewFollower()

	// Collect data from the original follow
	actorURL := activity.ActorID() // The "actor" is our follower.actor.ProfileURL

	if err := followerService.LoadByActivityPubFollower(context.session, model.FollowerTypeSearchDomain, primitive.NilObjectID, actorURL, &follower); err != nil {

		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Locating follower", "activityId: "+activity.ID(), "actorId: "+actorURL)
	}

	// Try to delete the existing follower record
	if err := followerService.Delete(context.session, &follower, "Removed by remote client"); err != nil {

		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Deleting follower", "followerId: "+follower.FollowerID.Hex())
	}

	// Voila!
	return nil
}
