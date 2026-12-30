package service

import (
	"net/http"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/asrules"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/uri"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Follow guarantees that the user is following the specified URL.  If the user is already following this actor,
// then the Following record is returned. If not, a new Following record is created.
func (service *Following) Follow(session data.Session, userID primitive.ObjectID, actorID string) (model.Following, error) {

	const location = "service.Following.Follow"

	// RULE: Follow is only ever pointed at an actor, so a hidden profile is refused before
	// anything is resolved or fetched (BUG-159)
	isPublic, err := service.userIsPublic(session, userID)

	if err != nil {
		return model.NewFollowing(), derp.Wrap(err, location, "Checking profile visibility", userID)
	}

	if !isPublic {
		return model.NewFollowing(), errHiddenProfile()
	}

	// If the actor ID is not a valid URL, it's probably a username/handle,
	// so try to resolve it into a URL using Sherlock/WebFinger.
	if uri.NotValidURL(actorID) {

		// Look up the Actor from the Activity service
		actor, err := service.activityService.GetActor(actorID)

		if err != nil {
			return model.NewFollowing(), derp.Wrap(err, location, "Finding Actor for URL", actorID)
		}

		actorID = actor.ID()
	}

	// Try to load the existing Following record for this user and URL
	following := model.NewFollowing()
	err = service.LoadByURL(session, userID, actorID, &following)

	if err == nil {

		// RULE: a Following blocked by a (since-deleted) rule resumes only on an explicit
		// re-follow like this one -- never automatically (R8)
		if following.Status == model.FollowingStatusBlocked {

			following.Status = model.FollowingStatusDoResume

			if err := service.Save(session, &following, "Followed again"); err != nil {
				return model.NewFollowing(), derp.Wrap(err, location, "Resuming blocked Following", following.FollowingID)
			}
		}

		return following, nil
	}

	if !derp.IsNotFound(err) {
		return model.NewFollowing(), derp.Wrap(err, location, "Loading following for user and URL", userID, actorID)
	}

	// If the record is not found, then create a new one
	following.UserID = userID
	following.URL = actorID

	if err := service.Connect(session, &following); err != nil {
		return model.NewFollowing(), derp.Wrap(err, location, "Connecting to ActivityPub actor", following.FollowingID)
	}

	// Success!
	return following, nil
}

// Connect attempts to connect to a new URL and determines how to follow it.
func (service *Following) Connect(session data.Session, following *model.Following) error {
	_, err := service.connect(session, following)
	return err
}

// connect does the work of Connect.  It also returns TRUE when the Actor could not be loaded
// and that failure has been written to the Following record.
func (service *Following) connect(session data.Session, following *model.Following) (bool, error) {

	const location = "service.Following.connect"

	// RULE: A healthy ActivityPub follow is already connected.  One that shows its owner a
	// problem, or that its owner is resuming, loads the Actor and sends a fresh Follow (D5).
	if (following.Method == model.FollowingMethodActivityPub) && !retriesOnSave(following.Status) {
		return false, nil
	}

	// RULE: R11 -- a Following cannot connect while a block still covers this actor.  This is
	// what makes the reveal below safe: BLOCK alone is refused, with a friendly message.
	disposition, err := service.ruleService.DispositionForKeys(session, following.UserID, model.ActorMatchKeys(following.URL), time.Now().Unix())

	if err != nil {
		return false, derp.Wrap(err, location, "Checking rules before connecting", following.URL)
	}

	if disposition.IsBlocked() {
		return false, derp.Validation("You have blocked this account. Remove the block rule before following it.")
	}

	// RULE: A hidden profile may follow a feed, but not an ActivityPub actor (BUG-159)
	isPublic, err := service.userIsPublic(session, following.UserID)

	if err != nil {
		return false, derp.Wrap(err, location, "Checking profile visibility", following.UserID)
	}

	// A record that is already known to be an actor is refused before anything is fetched
	if !isPublic && (following.Method == model.FollowingMethodActivityPub) {
		return false, errHiddenProfile()
	}

	// Try to load the Actor in the cache.
	//
	// RULE: an explicit follow is a deliberate request FOR this actor, not unsolicited content, so the
	// viewer's own rules must not refuse the fetch. R19 exists to keep hidden content from being pulled
	// in behind the User's back; it should never stop the User from acting on their own intent. Without
	// the reveal, merely MUTING an account made it impossible to follow -- and the failure surfaced as
	// a raw 403 that took down the whole enclosing form. BLOCK is still refused, above.
	client := service.activityService.UserClient(following.UserID)
	actor, err := client.Load(following.URL, asrules.WithReveal(true))

	if err != nil {

		// RULE: A peer that verifies signatures refuses the hidden profile's unpublished key (BUG-159)
		if !isPublic && isSignatureRefusal(err) {
			return false, errHiddenProfile()
		}

		if inner := service.SetStatusFailure(session, following, followingStatusMessage(err)); inner != nil {
			return false, derp.Wrap(inner, location, "Refreshing ActivityPub Actor; Unable to mark `Following` record as `Failure`", err)
		}
		return true, derp.Wrap(err, location, "Refreshing ActivityPub Actor")
	}

	// RULE: Only an ActivityPub actor has an inbox, and a hidden profile cannot follow one
	if !isPublic && actor.Inbox().NotNil() {
		return false, errHiddenProfile()
	}

	// Set values in the Following record...
	following.Label = actor.Name()
	following.ProfileURL = actor.ID()
	following.FollowersURL = actor.Get(vocab.PropertyFollowers).ID()
	following.IconURL = actor.IconOrImage().URL()
	following.Username = actor.UsernameOrID()

	// Persist, folding onto any existing follow of this actor so a duplicate (double-click,
	// concurrent request, or a create that raced another) updates the original row instead of
	// inserting a second one. profileUrl is resolved above, so reconciliation is now meaningful;
	// idx_Following_User_Profile_Unique is the backstop that turns a lost race into a retry.
	if err := service.reconcileAndSave(session, following, func() error {
		return service.SetStatusLoading(session, following)
	}); err != nil {
		return false, derp.Wrap(err, location, "Setting `Following` status to `Loading`", following.FollowingID)
	}

	// Prep arguments to send to queue consumers
	queueArgs := mapof.Any{
		"hostname":    service.hostname,
		"userId":      following.UserID.Hex(),
		"followingId": following.FollowingID.Hex(),
	}

	// Try to connect to push services (now, only ActivityPub).  Published post-commit:
	// the task references this Following record, so it must not run until the enclosing
	// transaction has committed (otherwise the worker's session cannot see the row).
	postcommit.Publish(session, service.queue, "ConnectPushService", queueArgs)

	// Kool-Aid man says "ooooohhh yeah!"
	return false, nil
}

// ConnectActivityPub attempts to connect to a remote user using ActivityPub.
func (service *Following) ConnectActivityPub(session data.Session, following *model.Following, remoteActor *streams.Document) error {

	const location = "service.Following.ConnectActivityPub"

	// Update the Following record with the remote URL
	following.ProfileURL = remoteActor.ID()
	following.FollowersURL = remoteActor.Get(vocab.PropertyFollowers).ID()
	following.StatusMessage = "Pending ActivityPub connection"

	// Try to get the Actor (don't need Following channel)
	localActor, err := service.userService.ActivityPubActor(session, following.UserID)

	if err != nil {
		return derp.Wrap(err, location, "Getting ActivityPub actor", following.UserID)
	}

	// Send the ActivityPub Follow request through the delivery pipeline, after this transaction commits
	followingURL := service.ActivityPubID(following)
	log.Debug().Str("loc", location).Msg("Sending ActivityPub Follow request to: " + remoteActor.ID())
	if err := service.outbox2Service.SendFollow(session, localActor.ActorID(), followingURL, remoteActor.ID()); err != nil {
		return derp.Wrap(err, location, "Sending Follow", remoteActor.ID())
	}

	// Success!
	return nil
}

// isSignatureRefusal returns TRUE if a failed load was refused with 401 or 403, which is how a
// peer that verifies HTTP Signatures answers a key it cannot fetch
func isSignatureRefusal(err error) bool {
	code := derp.ErrorCode(err)
	return (code == http.StatusUnauthorized) || (code == http.StatusForbidden)
}
