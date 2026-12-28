package consumer

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
)

// ConnectPushService connects a Following record to its source's push service, or marks it
// for polling, and then queues the first poll
func ConnectPushService(factory *service.Factory, session data.Session, user *model.User, following *model.Following, args mapof.Any) queue.Result {

	const location = "consumer.ConnectPushService"

	// success is a quick mix-in to trigger the first "poll"
	// of the new Following record after we connect.  Published post-commit so the
	// poll cannot run before this consumer's own transaction has committed, and signed
	// so that restarting a stalled load can cancel it.
	success := func() queue.Result {
		postcommit.Publish(session, factory.Queue(), "PollFollowing-Record", args, queue.WithSignature(pollFollowingSignature(following.FollowingID)))
		return queue.Success()
	}

	// RULE: A hidden profile cannot follow an actor, so a record already known to be one is
	// paused before anything is fetched (BUG-159)
	if following.Method == model.FollowingMethodActivityPub {
		if result, isPaused := pauseWhileHidden(factory, session, user, following); isPaused {
			return result
		}
	}

	// RULE: Only connect if both the host and following URL are on the same network.
	// Only local servers can connect to local actors, and only public-facing servers can
	// connect to public-facing actors.
	if uri.IsLocalHostname(factory.Host()) == uri.IsLocalHostname(following.ProfileURL) {

		// Load the Actor that we're trying to Follow
		actor, err := factory.ActivityStream().UserClient(user.UserID).Load(following.ActorURL())

		if err != nil {
			return queue.Error(derp.Wrap(err, location, "Loading ActivityPub Actor", "url: "+following.URL))
		}

		// Try to connect to ActivityPub actor (if present)
		if inbox := actor.Inbox(); inbox.NotNil() {

			// RULE: An actor is never sent a Follow from a hidden profile
			if result, isPaused := pauseWhileHidden(factory, session, user, following); isPaused {
				return result
			}

			if err := factory.Following().ConnectActivityPub(session, following, &actor); err != nil {
				return queue.Error(derp.Wrap(err, location, "Connecting to ActivityPub"))
			}
			return success()
		}
	}

	// Fall through means that we can't connect to a push service.
	// Update the status to "POLLING" and report a success because there's nothing more to do.
	if err := factory.Following().SetStatusPolling(session, following); err != nil {
		return queue.Error(derp.Wrap(err, location, "Updating Following status", following.FollowingID))
	}

	// Done
	return success()
}
