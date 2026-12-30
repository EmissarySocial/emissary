package activitypub_application

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
)

// init registers the handler for a relay's Reject of this domain's Follow
func init() {
	inboxRouter.Add(vocab.ActivityTypeReject, vocab.Any, func(context Context, activity streams.Document) error {

		const location = "handler.activitypub_application.ReceiveReject"

		// RULE: Only an answer to the Follow on record.  The object is the Follow, as an ID or
		// embedded, and reading its ID loads nothing.
		followID := activity.Object().ID()

		// RULE: An answer that names no Follow changes nothing, and gets the same 202 as any
		// other, so that a blocked sender's 202 looks no different
		if followID == "" {
			return nil
		}

		relayService := context.factory.Relay()
		relay := model.NewRelay()

		if err := relayService.LoadByFollowActivityID(context.session, followID, &relay); err != nil {

			// A Follow that is not a Relay's may be a hashtag subscription at tags.pub
			if derp.IsNotFound(err) {
				return answerTagRelay(context, followID, false)
			}

			return derp.Wrap(err, location, "Loading Relay", context.senderID)
		}

		// RULE: The answer is credited to the actor that signed it, never to one the body names.
		// The Relay service requires that actor to be on the relay's own origin.
		if err := relayService.SetStatusRejected(context.session, &relay, context.senderID); err != nil {
			return derp.Wrap(err, location, "Recording relay rejection", context.senderID)
		}

		// Thank you, next
		return nil
	})
}
