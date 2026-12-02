package activitypub_application

import (
	"github.com/benpate/derp"
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
)

// init registers the handler for a relay's Accept of this domain's Follow
func init() {
	inboxRouter.Add(vocab.ActivityTypeAccept, vocab.Any, func(context Context, activity streams.Document) error {

		const location = "handler.activitypub_application.ReceiveAccept"

		// RULE: Only a relay this domain follows.  The Relay service matches the Follow's ID
		// against the one on record, and requires the answer to come from that relay's own host.
		// The object is the Follow, as an ID or embedded, and reading its ID loads nothing.
		if err := context.factory.Relay().MarkAccepted(context.session, activity.Object().ID(), activity.ActorID()); err != nil {
			return derp.Wrap(err, location, "Recording relay acceptance", activity.ActorID())
		}

		// Welcome aboard
		return nil
	})
}
