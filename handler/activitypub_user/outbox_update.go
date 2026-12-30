package activitypub_user

import (
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
)

// init registers the handler for outbound Update activities whose object type has no handler of its own
func init() {
	outboxRouter.Add(vocab.ActivityTypeUpdate, vocab.Any, outbox_Update)
}

// outbox_Update sends an Update of one of this server's Objects to outbox_UpdateArticle, whatever its
// object's type, and every other Update to outbox_Wildcard
func outbox_Update(context Context, activity streams.Document) error {

	const location = "handler.activitypub_user.outbox_Update"

	// RULE: The router matches on the object's type, and a partial Update may leave it out,
	// so an Update of anything other than an Object keeps the wildcard's behavior
	if !isObjectUpdate(context, activity) {

		if err := outbox_Wildcard(context, activity); err != nil {
			return derp.Wrap(err, location, "Handling Update of a non-Object")
		}

		return nil
	}

	// Merge the Update into the Object
	if err := outbox_UpdateArticle(context, activity); err != nil {
		return derp.Wrap(err, location, "Handling Update of an Object")
	}

	// Ship it
	return nil
}

// isObjectUpdate returns TRUE if an Update's object is named by one of this server's Object URLs
func isObjectUpdate(context Context, activity streams.Document) bool {

	// An id that does not parse names something other than an Object, which is not an error here
	_, _, err := context.factory.Locator().ParseObject(activity.Object().ID())
	return err == nil
}
