package activitypub_application

import (
	"github.com/benpate/derp"
)

// answerTagRelay records a tags.pub relay's answer to the Follow that subscribed this domain
// to a hashtag.  An answer to any other Follow changes nothing.
func answerTagRelay(context Context, followID string, accepted bool) error {

	const location = "handler.activitypub_application.answerTagRelay"

	// RULE: The answer is credited to the actor that signed it, never to one the body names
	var err error

	if accepted {
		err = context.factory.TagRelay().Accept(context.session, followID, context.senderID)
	} else {
		err = context.factory.TagRelay().Reject(context.session, followID, context.senderID)
	}

	// An answer to a Follow this domain no longer has on record changes nothing
	if derp.IsNotFound(err) {
		return nil
	}

	if err != nil {
		return derp.Wrap(err, location, "Recording tag relay answer", followID, accepted)
	}

	// Message received
	return nil
}
