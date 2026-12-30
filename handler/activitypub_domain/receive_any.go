package activitypub_domain

import (
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/rs/zerolog/log"
)

// init registers the wildcard handler that drops unrecognized activities
func init() {
	// Wildcard handler to drop any unrecognized activities
	inboxRouter.Add(vocab.Any, vocab.Any, func(context Context, activity streams.Document) error {
		log.Trace().Str("domain", context.factory.Host()).Str("activityType", activity.Type()).Msg("Received unrecognized ActivityPub activity")
		return nil
	})
}
