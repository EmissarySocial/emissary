package activitypub_application

import (
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
)

// init registers the wildcard handler for everything a relay sends in its own name that is not
// an answer to this domain's Follow
func init() {
	inboxRouter.Add(vocab.Any, vocab.Any, func(context Context, activity streams.Document) error {

		// RULE: Relayed content, as an Announce that the relay signs for itself is.  It is
		// queued with the posts the relay forwards, so the consumer decides for both.
		queueRelayed(context, activity)
		return nil
	})
}
