package activitypub_stream

import (
	"github.com/EmissarySocial/emissary/handler/activitypub"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/rs/zerolog/log"
)

// init registers the handlers that boost inbound activities to this Stream's followers
func init() {
	streamRouter.Add(vocab.ActivityTypeCreate, vocab.Any, BoostAny)
	streamRouter.Add(vocab.ActivityTypeUpdate, vocab.Any, BoostAny)
	streamRouter.Add(vocab.ActivityTypeUndo, vocab.Any, BoostAny)

	streamRouter.Add(vocab.ActivityTypeAnnounce, vocab.Any, BoostAny)
	streamRouter.Add(vocab.ActivityTypeLike, vocab.Any, BoostAny)
	streamRouter.Add(vocab.ActivityTypeDislike, vocab.Any, BoostAny)
}

// BoostAny handles inbound Create/Update/Announce/Like/Dislike activities on a Stream: it caches
// the activity (or its object), projects a Like/Dislike/Announce into the Stream's response
// collection, and re-announces the activity to the Stream's followers.
func BoostAny(context Context, activity streams.Document) error {

	const location = "handler.activitypub_stream.BoostAny"

	// RULE: Require "boost-inbox" setting
	if !context.actor.BoostInbox {
		return derp.NotFound("activitypub_stream.inboxRouter", "Actor does not have an Inbox")
	}

	// RULE: A Create or Update carries only its actor's own objects, checked before any other work
	// so a forgery costs no rule lookups.  The activity's own id was bound in ReceiveRequest (D18).
	if err := requireOwnObject(activity); err != nil {
		return derp.Wrap(err, location, "Validating object origin", activity.ActorID())
	}

	// RULE: If "followers-only" is set, then only accept activities from followers
	if context.actor.BoostFollowersOnly {
		if !context.factory.Follower().IsActivityPubFollower(context.session, model.FollowerTypeStream, context.stream.StreamID, activity.ActorID()) {
			return derp.Forbidden(location, "Must be a follower to post to this Actor", activity.ActorID())
		}
	}

	// RULE: never cache or amplify content from a blocked/muted actor. ReceiveRequest judged the sender by
	// admin-tier rules, and announce() re-broadcasts to every follower, so block AND mute suppress it here.
	if context.disposition.IsFiltered() {
		return nil
	}

	activityService := context.factory.ActivityStream() // nolint:scopeguard (readability)

	switch activity.Type() {

	case vocab.ActivityTypeCreate:

		object, err := cacheObject(context, activity)

		if err != nil {
			return derp.Wrap(err, location, "Inserting object", activity.Object().ID())
		}

		return announce(context, object)

	case vocab.ActivityTypeUpdate:

		// RULE: The cached copy is stale, so a load must go past it to the object's own server
		if _, err := cacheObject(context, activity, ascache.WithWriteOnly()); err != nil {
			return derp.Wrap(err, location, "Updating object", activity.Object().ID())
		}

		return nil

	case vocab.ActivityTypeAnnounce:

		// RULE: An announced object usually lives on another origin, so the embedded copy is never
		// trusted.  Loading it by id fetches the copy its own host serves, and caches that one.
		object, err := activityService.AppClient().Load(activity.Object().ID())

		if err != nil {
			return derp.Wrap(err, location, "Loading announced object", activity.Object().ID())
		}

		return announce(context, object)

	default:
		if err := activityService.Save(activity); err != nil {
			return derp.Wrap(err, location, "Saving activity", activity.ID())
		}
		return announce(context, activity)
	}
}

// cacheObject caches the object of a Create or Update, and returns it. An object that cannot be
// cached as it arrived is loaded from its own server, with the options provided.
func cacheObject(context Context, activity streams.Document, options ...any) (streams.Document, error) {

	const location = "handler.activitypub_stream.cacheObject"

	activityService := context.factory.ActivityStream()
	object := activity.Object()

	// RULE: The shared cache answers every Domain, so only a post that its actor wrote is taken as it arrived
	if !activitypub.CanCacheObject(activity) {

		loaded, err := activityService.AppClient().Load(object.ID(), options...)

		if err != nil {
			return streams.NilDocument(), derp.Wrap(err, location, "Loading object", object.ID())
		}

		return loaded, nil
	}

	if err := activityService.Save(object); err != nil {
		return streams.NilDocument(), derp.Wrap(err, location, "Saving object", object.ID())
	}

	return object, nil
}

// requireOwnObject returns a Forbidden error when a Create or Update carries an object whose id does
// not share its actor's origin, including an object with no id or a urn:uuid.
func requireOwnObject(activity streams.Document) error {

	const location = "handler.activitypub_stream.requireOwnObject"

	// Only Create and Update speak for their objects.  An Announce names someone else's, and is
	// loaded from its own host instead of trusted. (BUG-223)
	switch activity.Type() {
	case vocab.ActivityTypeCreate, vocab.ActivityTypeUpdate:
	default:
		return nil
	}

	if object := activity.Object(); !object.IsSameOrigin(activity.ActorID()) {
		return derp.Forbidden(location, "Object must share the actor's origin", activity.ActorID(), object.ID())
	}

	return nil
}

// announce boosts an activity to the Stream's followers, and keeps the Announce in the Stream's outbox
func announce(context Context, activity streams.Document) error {

	const location = "handler.activityPub_stream.announce"

	// Try to load the Actor for this Stream
	actor, err := context.ActivityPubActor()

	if err != nil {
		return derp.Wrap(err, location, "Loading actor", context.stream)
	}

	// Store the Announce in the Stream's outbox, and deliver it after this transaction commits
	log.Debug().Msg("Announcing document to followers")

	if _, err := context.factory.Outbox2().PublishAnnounce(context.session, model.ActorTypeStream, context.stream.StreamID, actor.ActorID(), activity); err != nil {
		return derp.Wrap(err, location, "Announcing activity", context.stream.StreamID)
	}

	return nil
}
