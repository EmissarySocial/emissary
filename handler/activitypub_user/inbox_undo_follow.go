package activitypub_user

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
	inboxRouter.Add(vocab.ActivityTypeUndo, vocab.ActivityTypeFollow, inbox_UndoFollow)
}

// inbox_UndoFollow handles an inbound "Undo/Follow" activity, which a remote user sends
// to unfollow an actor on this server.
func inbox_UndoFollow(context Context, activity streams.Document) error {

	const location = "handler.activitypub_user.inbox_UndoFollow"

	// Try to load the existing follower record
	followerService := context.factory.Follower()
	follower := model.NewFollower()

	// Collect data from the original follow
	actorURL := activity.ActorID() // The "actor" is our follower.actor.ProfileURL

	if err := followerService.LoadByActivityPubFollower(context.session, model.FollowerTypeUser, context.user.UserID, actorURL, &follower); err != nil {

		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Locating follower", "activityId: "+activity.ID(), "userId: "+context.user.UserID.Hex(), "actorId: "+actorURL)
	}

	// Try to delete the existing follower record
	if err := followerService.Delete(context.session, &follower, "Removed by remote client"); err != nil {

		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Deleting follower", "followerId: "+follower.FollowerID.Hex())
	}

	// Remove the corresponding FOLLOW notification (if any), matched by the unfollowing actor.
	// The central NotifyFromActivity hook already attempts this for embedded Undo/Follow objects;
	// this repeats it (idempotently) to also cover any Undo whose object had to be dereferenced to
	// route here.  A cleanup failure must not fail the unfollow.
	if err := context.factory.Notification().DeleteFollowByActor(context.session, context.user.UserID, actorURL, "unfollow"); err != nil {
		derp.Report(derp.Wrap(err, location, "Deleting follow notification", context.user.UserID, actorURL))
	}

	// Voila!
	return nil
}
