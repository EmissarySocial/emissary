package activitypub_user

import (
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
)

// init registers the handler for outbound Update/Article activities
func init() {
	outboxRouter.Add(vocab.ActivityTypeUpdate, vocab.ObjectTypeArticle, outbox_UpdateArticle)
}

// outbox_UpdateArticle merges a partial Update into one of the User's Objects, and delivers the whole result
func outbox_UpdateArticle(context Context, activity streams.Document) error {

	const location = "handler.activitypub_user.outbox_UpdateArticle"

	// Merge the update into the Object and put the activity into the User's outbox (which delivers it to every recipient)
	activityURL, err := context.factory.Object().UpdateAddressed(context.session, context.user.UserID, activity)

	if err != nil {
		return derp.Wrap(err, location, "Updating addressed object")
	}

	// Write the response to the client, with the activity's id in its own header
	context.context.Response().Header().Set("X-Activity-Id", activityURL)
	return respondCreated(context, "")
}
