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

// jwtUpgradeTimeout bounds one run, which reads at most a month of legacy keys
const jwtUpgradeTimeout = 2 * time.Minute

// JWTUpgrade seals into a Domain's own database every unexpired signing key that the common
// database still holds.  A second run finds nothing to do.
func JWTUpgrade(factory *service.Factory, _ mapof.Any) queue.Result {

	const location = "consumer.JWTUpgrade"

	ctx, cancel := context.WithTimeout(context.Background(), jwtUpgradeTimeout)
	defer cancel()

	copied, err := factory.JWT().CopyLegacyKeys(ctx)

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Copying legacy JWT keys", factory.Hostname()))
	}

	if copied > 0 {
		log.Info().Str("host", factory.Hostname()).Int("copied", copied).Msg("Task: JWTUpgrade")
	}

	// Moved in and unpacked
	return queue.Success()
}
