package activitypub_application

import (
	"github.com/benpate/derp"
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// init registers the handler for a relay's Reject of this domain's Follow
func init() {
	inboxRouter.Add(vocab.ActivityTypeReject, vocab.Any, func(context Context, activity streams.Document) error {

		const location = "handler.activitypub_application.ReceiveReject"

		// RULE: A blocked relay may not answer.  This inbox has no block gate at the wire, so
		// this is the only check.
		blocked, err := context.factory.Rule().IsActorBlocked(context.session, primitive.NilObjectID, activity)

		if err != nil {
			return derp.Wrap(err, location, "Checking block rules", activity.ActorID())
		}

		if blocked {
			return derp.Forbidden(location, "Blocked by rule", activity.ActorID())
		}

		// RULE: Only a relay this domain follows.  The Relay service matches the Follow's ID
		// against the one on record, and requires the answer to come from that relay's own host.
		// The object is the Follow, as an ID or embedded, and reading its ID loads nothing.
		if err := context.factory.Relay().MarkRejected(context.session, activity.Object().ID(), activity.ActorID()); err != nil {
			return derp.Wrap(err, location, "Recording relay rejection", activity.ActorID())
		}

		// Thank you, next
		return nil
	})
}
