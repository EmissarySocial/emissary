package consumer

import (
	"context"
	"time"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/rs/zerolog/log"
)

// purgeJWTKeysTimeout bounds one run, which deletes at most a few keys
const purgeJWTKeysTimeout = time.Minute

// PurgeJWTKeys deletes a Domain's signing keys that are too old to verify a token
func PurgeJWTKeys(factory *service.Factory, _ mapof.Any) queue.Result {

	const location = "consumer.PurgeJWTKeys"

	log.Trace().Msg("Task: PurgeJWTKeys")

	ctx, cancel := context.WithTimeout(context.Background(), purgeJWTKeysTimeout)
	defer cancel()

	if err := factory.JWT().PurgeExpiredKeys(ctx); err != nil {
		return queue.Error(derp.Wrap(err, location, "Purging expired JWT keys", factory.Hostname()))
	}

	// Taking out the trash
	return queue.Success()
}
