package activitypub_stream

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
)

// init registers the handler for inbound Undo/Follow activities
func init() {

	// RULE: Only an Undo takes back a Follow. A Delete may arrive unsigned, so its actor is
	// unverified, and a Delete/Follow would let anyone remove any follower (BUG-006021)
	streamRouter.Add(vocab.ActivityTypeUndo, vocab.ActivityTypeFollow, undoFollow)
}

// undoFollow handles an inbound "Undo/Follow" activity, which a remote actor sends
// to unfollow a Stream on this server.
func undoFollow(context Context, activity streams.Document) error {

	const location = "handler.activitypub_stream.undoFollow"

	// Read the original Follow. LoadLink keeps an embedded Follow as sent, and fetches one
	// named by URL; one that cannot be loaded, or is no Follow, leaves nothing to remove.
	originalFollow := activity.Object().LoadLink()

	if !originalFollow.Types().Contains(vocab.ActivityTypeFollow) {
		return nil
	}

	// RULE: Only the actor who followed may unfollow. The Follow is whatever its URL serves,
	// so its actor proves nothing until it matches the signed actor (BUG-006021)
	actorURL := originalFollow.ActorID() // The "actor" of the original follow is our follower.actor.ProfileURL

	if actorURL != activity.ActorID() {
		return derp.Forbidden(location, "Actor undoing this Follow must be the actor who followed", activity.ActorID(), actorURL)
	}

	// Find the Stream that was followed
	streamURL := originalFollow.Object().ID() // The "object" of the original follow is our local StreamURL
	streamID, err := context.factory.Stream().ParseURL(context.session, streamURL)

	if err != nil {
		return derp.Wrap(err, location, "Invalid User URL", streamURL)
	}

	// Try to load the existing follower record
	followerService := context.factory.Follower()
	follower := model.NewFollower()

	if err := followerService.LoadByActivityPubFollower(context.session, model.FollowerTypeStream, streamID, actorURL, &follower); err != nil {

		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Loading Follower", "activityId: "+activity.ID(), "streamId: "+streamID.Hex(), "actorId: "+actorURL)
	}

	// Try to delete the existing follower record
	if err := followerService.Delete(context.session, &follower, "Removed by remote client"); err != nil {
		return derp.Wrap(err, location, "Deleting follower", "followerId: "+follower.FollowerID.Hex())
	}

	// Voila!
	return nil
}
