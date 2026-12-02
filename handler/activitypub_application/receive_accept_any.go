package activitypub_application

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
)

// init registers the handler for a relay's Accept of this domain's Follow
func init() {
	inboxRouter.Add(vocab.ActivityTypeAccept, vocab.Any, func(context Context, activity streams.Document) error {

		const location = "handler.activitypub_application.ReceiveAccept"

		// RULE: Only an answer to the Follow on record.  The object is the Follow, as an ID or
		// embedded, and reading its ID loads nothing.
		relayService := context.factory.Relay()
		relay := model.NewRelay()

		if err := relayService.LoadByFollowActivityID(context.session, activity.Object().ID(), &relay); err != nil {

			// An answer to a Follow this domain no longer has on record changes nothing
			if derp.IsNotFound(err) {
				return nil
			}

			return derp.Wrap(err, location, "Loading Relay", activity.ActorID())
		}

		// The Relay service requires the answer to come from that relay's own host
		if err := relayService.SetStatusAccepted(context.session, &relay, activity.ActorID()); err != nil {
			return derp.Wrap(err, location, "Recording relay acceptance", activity.ActorID())
		}

		// Welcome aboard
		return nil
	})
}
