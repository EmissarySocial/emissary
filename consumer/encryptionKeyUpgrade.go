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

// encryptionKeyUpgradeTimeout bounds one run, which reads the whole EncryptionKey collection
const encryptionKeyUpgradeTimeout = 5 * time.Minute

// EncryptionKeyUpgrade leaves each actor in a Domain one EncryptionKey for each algorithm, and
// seals every private key that is still stored in plaintext.  A second run finds nothing to do.
func EncryptionKeyUpgrade(factory *service.Factory, _ mapof.Any) queue.Result {

	const location = "consumer.EncryptionKeyUpgrade"

	// RULE: No transaction, because MongoDB builds no index inside one
	ctx, cancel := context.WithTimeout(context.Background(), encryptionKeyUpgradeTimeout)
	defer cancel()

	session, err := factory.Server().Session(ctx)

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Opening database session", factory.Hostname()))
	}

	defer session.Close()

	keyService := factory.EncryptionKey()

	// Duplicates go first, so that no key is sealed only to be removed
	removed, err := keyService.RemoveDuplicates(session)

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Removing duplicate EncryptionKeys", factory.Hostname()))
	}

	sealed, err := keyService.SealPrivateKeys(session)

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Sealing private keys", factory.Hostname()))
	}

	if (removed > 0) || (sealed > 0) {
		log.Info().Str("host", factory.Hostname()).Int("removed", removed).Int("sealed", sealed).Msg("Task: EncryptionKeyUpgrade")
	}

	// There can be only one
	return queue.Success()
}
