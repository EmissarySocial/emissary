package consumer

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/rs/zerolog/log"
)

// deleteAccountNote is the journal note on every record a deleted account removes
const deleteAccountNote = "Remote account deleted"

// ReceiveActivityPubDeleteAccount removes what this Domain stores about a remote account that
// deleted itself: its Followers, its Followings and their news items, and its cached actor.
func ReceiveActivityPubDeleteAccount(factory *service.Factory, session data.Session, args mapof.Any, finalAttempt bool) queue.Result {

	const location = "consumer.ReceiveActivityPubDeleteAccount"

	// Collect arguments
	actorID := args.GetString("actorId")

	if actorID == "" {
		return queue.Failure(derp.Internal(location, "Missing 'actorId' argument"))
	}

	// RULE: An unverified Delete removes nothing until the account's own server says it is gone
	if !args.GetBool("verified") {

		// An actor is public, so the application signs. A hidden User's signature cannot be checked,
		// and the 403 it draws would read as a suspended account.
		client := factory.ActivityStream().AppClient()
		gone, err := isGoneAtOrigin(client, actorID, true) // TODO: this should probably be defined in the client, not here.

		if err != nil {
			return originRetryResult(derp.Wrap(err, location, "Asking origin", actorID), finalAttempt)
		}

		if !gone {
			log.Debug().Str("loc", location).Str("actorId", actorID).Msg("Origin still serves the account; keeping it")
			return queue.Success()
		}
	}

	// Remove everything that names the account
	if err := removeAccount(factory, session, actorID); err != nil {
		return queue.Error(derp.Wrap(err, location, "Removing account", actorID))
	}

	// So long, and thanks for all the fish
	return queue.Success()
}

// removeAccount deletes an account's Followers, marks its Followings GONE and removes their news
// items, and drops its cached actor
func removeAccount(factory *service.Factory, session data.Session, actorID string) error {

	const location = "consumer.removeAccount"

	// Every parent the account followed loses it
	if err := factory.Follower().DeleteByActor(session, actorID, deleteAccountNote); err != nil {
		return derp.Wrap(err, location, "Deleting Followers", actorID)
	}

	// Every User who followed the account keeps the Following, marked GONE, without its posts
	followingService := factory.Following()
	followings, err := followingService.QueryByProfileURL(session, actorID)

	if err != nil {
		return derp.Wrap(err, location, "Loading Followings", actorID)
	}

	for _, following := range followings {

		if following.Status != model.FollowingStatusGone {
			if err := followingService.SetStatusGone(session, &following, deleteAccountNote); err != nil {
				return derp.Wrap(err, location, "Marking Following GONE", "followingId: "+following.FollowingID.Hex())
			}
		}

		if err := factory.NewsFeed().DeleteByOrigin(session, following.FollowingID, deleteAccountNote); err != nil {
			return derp.Wrap(err, location, "Deleting news items", "followingId: "+following.FollowingID.Hex())
		}
	}

	// Drop the cached actor, and every private copy of it
	if err := factory.ActivityStream().Delete(actorID); err != nil {
		return derp.Wrap(err, location, "Deleting cached actor", actorID)
	}

	return nil
}
