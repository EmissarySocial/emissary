package activitypub_application

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// init registers the handler for a relay announcing a tagged post
func init() {
	inboxRouter.Add(vocab.ActivityTypeAnnounce, vocab.Any, func(context Context, activity streams.Document) error {

		const location = "handler.activitypub_application.ReceiveAnnounce"

		// RULE: Only relays the @application actor follows may hand it posts.  Any other
		// Announce is one a classic relay signs for itself, which this route took from "*/*".
		tagRelay := model.NewTagRelay()
		if err := context.factory.TagRelay().LoadByActorURL(context.session, activity.ActorID(), &tagRelay); err != nil {
			if derp.IsNotFound(err) {
				return queueRelayed(context, activity)
			}
			return derp.Wrap(err, location, "Loading TagRelay", activity.ActorID())
		}

		// Load the announced post, which also puts it in the shared cache for delivery
		post, err := activity.Object().Load()

		if err != nil {
			return derp.Wrap(err, location, "Loading announced post", activity.Object().ID())
		}

		// Offer the post to everyone here who follows one of its #hashtags
		context.factory.TagFollow().QueueDelivery(context.session, post, primitive.NilObjectID)
		return nil
	})
}
