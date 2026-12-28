package consumer

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/rs/zerolog/log"
)

// ScheduleDaily queues the next day's worth of scheduled tasks for every Domain
func ScheduleDaily(serverFactory ServerFactory) queue.Result {

	const location = "consumer.ScheduleDaily"
	log.Trace().Str("location", location).Msg("Running Daily Tasks...")

	// Schedule the next batch of daily tasks
	if err := scheduler_MakeDailyTasks(serverFactory); err != nil {
		return queue.Error(err)
	}

	// Schedule the next batch of hourly tasks
	if err := scheduler_MakeHourlyTasks(serverFactory); err != nil {
		return queue.Error(err)
	}

	q := serverFactory.Queue()

	// Add a "Purge ActivityStream Cache" task to the queue
	q.NewTask("PurgeActivityStreamCache", mapof.Any{})

	// Add a "Purge Errors" task to the queue
	q.NewTask("PurgeErrors", mapof.Any{})

	// Add a "Purge Dome Log" task to the queue
	q.NewTask("PurgeDomeLog", mapof.Any{})

	// Check whether the hosts that Floodgate marked dormant have come back
	q.NewTask(TaskProbeDormantHosts, mapof.Any{})

	// Daily tasks for each domain
	for factory := range serverFactory.RangeDomains() {

		// Add "Recycle" tasks to the queue
		q.NewTask("RecycleDomain", mapof.Any{"hostname": factory.Hostname()})

		// Add "PurgeImports" tasks to the queue
		q.NewTask("PurgeImports", mapof.Any{"hostname": factory.Hostname()})

		// Add "PurgeJWTKeys" tasks to the queue
		q.NewTask(service.JWTPurgeTaskName, mapof.Any{"hostname": factory.Hostname()})

		// Add "PurgeNotifications" tasks to the queue
		q.NewTask("PurgeNotifications", mapof.Any{"hostname": factory.Hostname()})

		// Add "PurgeNewsFeed" tasks to the queue
		q.NewTask("PurgeNewsFeed", mapof.Any{"hostname": factory.Hostname()})

		// Add "PurgeStagedUploads" tasks to the queue
		q.NewTask("PurgeStagedUploads", mapof.Any{"hostname": factory.Hostname()})

		// Refresh each Starter Pack from its remote Collection
		q.NewTask("SyncStarterPacks", mapof.Any{"hostname": factory.Hostname()})
	}

	// Stupendous.
	return queue.Success()
}
