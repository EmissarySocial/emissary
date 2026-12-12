package consumer

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
)

// ScheduleStartup queues the one-time tasks that run when the server starts.
func ScheduleStartup(serverFactory ServerFactory) queue.Result {

	const location = "consumer.ScheduleStartup"

	// Repair every Stripe Connect Connection whose webhook secret was never stored.  This runs on
	// every boot, and does nothing once each Connection holds its secret (see AGENTS.md).
	for factory := range serverFactory.RangeDomains() {

		if !factory.Connection().StripeConnectNeedsRepair() {
			continue
		}

		// RULE: Signed per domain.  Every server runs ScheduleStartup, and two repairs at once
		// would each register a webhook endpoint.
		hostname := factory.Hostname()

		task := queue.NewTask(
			"RepairStripeConnect",
			mapof.Any{"hostname": hostname},
			queue.WithSignature("RepairStripeConnect:"+hostname),
		)

		if err := serverFactory.Queue().Publish(task); err != nil {
			derp.Report(derp.Wrap(err, location, "Queueing Stripe Connect repair", hostname))
		}
	}

	// Fill the fingerprint of every Stream that followers received before fingerprints were
	// recorded.  This runs on every boot, and does nothing once no placeholder is left.
	for factory := range serverFactory.RangeDomains() {

		// RULE: Signed per domain, so that the servers booting together queue one fill between them
		hostname := factory.Hostname()

		task := queue.NewTask(
			service.StreamFillFingerprintsTaskName,
			mapof.Any{"hostname": hostname},
			queue.WithSignature(service.StreamFillFingerprintsTaskName+":"+hostname),
		)

		if err := serverFactory.Queue().Publish(task); err != nil {
			derp.Report(derp.Wrap(err, location, "Queueing fingerprint fill", hostname))
		}
	}

	// Leave each actor one EncryptionKey for each algorithm, and seal every private key that is
	// still in plaintext.  This runs on every boot, and finds nothing to do once it has run.
	for factory := range serverFactory.RangeDomains() {

		// RULE: Signed per domain, so that the servers booting together queue one upgrade between them
		hostname := factory.Hostname()

		task := queue.NewTask(
			service.EncryptionKeyUpgradeTaskName,
			mapof.Any{"hostname": hostname},
			queue.WithSignature(service.EncryptionKeyUpgradeTaskName+":"+hostname),
		)

		if err := serverFactory.Queue().Publish(task); err != nil {
			derp.Report(derp.Wrap(err, location, "Queueing EncryptionKey upgrade", hostname))
		}
	}

	// Seal each unexpired signing key from the common database into each Domain's own database.
	// This runs on every boot, so a key that a server on older code writes is copied at the next one.
	for factory := range serverFactory.RangeDomains() {

		// RULE: Signed per domain, so that the servers booting together queue one copy between them
		hostname := factory.Hostname()

		task := queue.NewTask(
			service.JWTUpgradeTaskName,
			mapof.Any{"hostname": hostname},
			queue.WithSignature(service.JWTUpgradeTaskName+":"+hostname),
		)

		if err := serverFactory.Queue().Publish(task); err != nil {
			derp.Report(derp.Wrap(err, location, "Queueing JWT upgrade", hostname))
		}
	}

	// Stupendous.
	return queue.Success()
}
