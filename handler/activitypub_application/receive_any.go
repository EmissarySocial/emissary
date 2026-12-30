package activitypub_application

import (
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
)

// init registers the wildcard handler for everything a relay sends in its own name that is not
// an answer to this domain's Follow
func init() {
	inboxRouter.Add(vocab.Any, vocab.Any, func(context Context, activity streams.Document) error {

		// RULE: Relayed content, as an Announce that the relay signs for itself is.  It is
		// queued with the posts the relay forwards, so the consumer decides for both.
		return queueRelayed(context, activity)
	})
}
