package consumer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/delivery"
	"github.com/EmissarySocial/hannibal/sender"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// TestConsumer_IgnoresUnknownTasks confirms that a task Emissary does not own is passed back to
// the queue.  The nil ServerFactory is the proof: a task that was recognized would reach for it.
func TestConsumer_IgnoresUnknownTasks(t *testing.T) {

	consumer := New(nil)

	for _, name := range []string{"", "NotATask", "geocode", "Geocode-Extra"} {
		result := consumer.Run(queue.Task{Name: name, Arguments: mapof.NewAny()})
		require.Equal(t, queue.ResultStatusIgnored, result.Status, "task %q", name)
	}
}

// TestConsumer_Run_ClaimsGeocode confirms that the name the geocode retry is published under is
// one the consumer claims, because an unclaimed task is failed and never run (BUG-242)
func TestConsumer_Run_ClaimsGeocode(t *testing.T) {

	// The task has no hostname, so it stops in WithFactory, which only a claimed task reaches
	result := New(nil).Run(queue.Task{Name: service.TaskGeocode, Arguments: mapof.NewAny()})
	require.Equal(t, queue.ResultStatusFailure, result.Status)

	// The name that was published until BUG-242 is claimed by no one
	result = New(nil).Run(queue.Task{Name: "GeocodeAddress", Arguments: mapof.NewAny()})
	require.Equal(t, queue.ResultStatusIgnored, result.Status)
}

// TestConsumer_LifecycleHooksAreSilent pins the DEFAULT of the three outcome hooks.  They run for
// every task in the system, and only SyncStreamSource acts on them today -- see
// syncStreamSource_test.go.  The nil ServerFactory is the proof: a hook that dispatched would
// reach for it.
func TestConsumer_LifecycleHooksAreSilent(t *testing.T) {

	consumer := New(nil)
	task := queue.Task{Name: "Geocode", Arguments: mapof.NewAny(), RetryCount: 3, RetryMax: 8}
	failure := errors.New("something went wrong")

	require.NoError(t, consumer.OnSuccess(task))
	require.NoError(t, consumer.OnError(task, failure))
	require.NoError(t, consumer.OnFailure(task, failure))
}

// TestConsumer_OnPublish_SetsPriority confirms that a task entering the queue takes its priority
// from the table in PreProcessor, and that a priority its publisher chose is kept
func TestConsumer_OnPublish_SetsPriority(t *testing.T) {

	consumer := New(nil)

	// A task with no priority takes the one listed for its name
	for name, expected := range map[string]int{
		"Geocode":                              64,
		service.StreamOutboxTaskName:           16,
		service.StreamFillFingerprintsTaskName: 256,
		service.EncryptionKeyUpgradeTaskName:   256,
		service.JWTUpgradeTaskName:             16,
		service.JWTPurgeTaskName:               1024,
		"RecycleDomain":                        1024,
	} {
		task := queue.NewTask(name, mapof.NewAny())
		require.Equal(t, -1, task.Priority, "a new task starts with no priority")
		require.NoError(t, consumer.OnPublish(&task))
		require.Equal(t, expected, task.Priority, name)
	}

	// A priority that the publisher chose is kept
	chosen := queue.NewTask("Geocode", mapof.NewAny(), queue.WithPriority(8))
	require.NoError(t, consumer.OnPublish(&chosen))
	require.Equal(t, 8, chosen.Priority)

	// A name that the table does not list is left for the queue's default
	unknown := queue.NewTask("NotInTheTable", mapof.NewAny())
	require.NoError(t, consumer.OnPublish(&unknown))
	require.Equal(t, -1, unknown.Priority)
}

// TestConsumer_PrioritiesReachTheQueue confirms that a queue built with this Consumer stores a
// background task under the priority the table lists, not the queue's default
func TestConsumer_PrioritiesReachTheQueue(t *testing.T) {

	storage := &recordingStorage{}
	taskQueue := queue.New(queue.WithConsumers(New(nil)), queue.WithStorage(storage), queue.WithRunImmediatePriority(32))
	t.Cleanup(taskQueue.Stop)

	require.NoError(t, taskQueue.Publish(queue.NewTask("RecycleDomain", mapof.NewAny())))
	require.Equal(t, []int{1024}, storage.priorities())
}

// recordingStorage is a queue.Storage that keeps every task saved to it, and hands none back
type recordingStorage struct {
	mutex sync.Mutex
	saved []queue.Task
}

// GetTasks returns no tasks, so that a stored task stays where the test can read it
func (storage *recordingStorage) GetTasks() ([]queue.Task, error) {
	return nil, nil
}

// SaveTask records the task
func (storage *recordingStorage) SaveTask(task queue.Task) error {
	storage.mutex.Lock()
	defer storage.mutex.Unlock()
	storage.saved = append(storage.saved, task)
	return nil
}

// DeleteTask does nothing, because no task is handed out
func (storage *recordingStorage) DeleteTask(string) error {
	return nil
}

// DeleteTaskBySignature does nothing, because no task is handed out
func (storage *recordingStorage) DeleteTaskBySignature(string) error {
	return nil
}

// LogFailure does nothing, because no task runs
func (storage *recordingStorage) LogFailure(queue.Task) error {
	return nil
}

// priorities returns the priority of every saved task, in order
func (storage *recordingStorage) priorities() []int {

	storage.mutex.Lock()
	defer storage.mutex.Unlock()

	result := make([]int, 0, len(storage.saved))

	for _, task := range storage.saved {
		result = append(result, task.Priority)
	}

	return result
}

// TestEncryptionKeyUpgradeMustWait confirms that the upgrade task waits until the database has
// named every key's algorithm, and runs from that version on
func TestEncryptionKeyUpgradeMustWait(t *testing.T) {
	require.True(t, encryptionKeyUpgradeMustWait(0))
	require.True(t, encryptionKeyUpgradeMustWait(service.EncryptionKeyUpgradeDatabaseVersion-1))
	require.False(t, encryptionKeyUpgradeMustWait(service.EncryptionKeyUpgradeDatabaseVersion))
	require.False(t, encryptionKeyUpgradeMustWait(service.EncryptionKeyUpgradeDatabaseVersion+1))
}

// TestConsumer_Run_ClaimsEveryWrappedTask confirms that each task that runs for one domain is
// claimed, and fails for good when its arguments name no domain
func TestConsumer_Run_ClaimsEveryWrappedTask(t *testing.T) {

	// The nil ServerFactory is the proof that each one stops in WithFactory, before any lookup
	consumer := New(nil)

	names := []string{
		"AddToCollection",
		service.TaskCheckFollowingLoad,
		"ConnectPushService",
		"CrawlContext",
		"CrawlUpReplyTree",
		"CrawlDownReplyTree",
		service.TaskDeleteAttachmentFiles,
		"DeleteEmptySearchQuery",
		"DeleteStream",
		service.TaskFetchLinkPreview,
		service.TaskGeocode,
		"ImportStartup",
		"ImportItems",
		service.MailingListAddMember,
		service.MailingListRemoveMember,
		"MakeStreamArchive",
		"MoveUser",
		sender.OutboxSendToAllRecipients,
		sender.OutboxSendToSingleRecipient,
		"Outbox-Publish",
		delivery.TaskFanOut,
		delivery.TaskSend,
		service.TaskOutbox2Email,
		"PollFollowing-Index",
		"PollFollowing-Feed",
		"PollFollowing-Record",
		"PublishRealtimeMessage",
		"PurgeImports",
		"PurgeNewsFeed",
		"PurgeNotifications",
		"PurgeStagedUploads",
		"Rule-Cleanup",
		"ReceiveActivityPub-Add",
		"ReceiveActivityPub-Delete",
		"ReceiveActivityPub-Move",
		service.TaskReceiveReaction,
		service.TaskReceiveSharedInbox,
		"ReconcileStripeSubscriptions",
		service.TaskRecountFolderLoading,
		service.TaskRecountUser,
		"RecycleDomain",
		"ReindexActivityStream",
		"RepairStripeConnect",
		service.TaskSendDeleteQuoteAuthorization,
		"SendNotificationEmails",
		"SendSearchResult",
		"SendSearchResult-SearchQuery",
		"SendWebPushNotification",
		"Shuffle",
		service.TaskSyncStreamSource,
		service.TaskSyncStreamSourceAttachment,
		service.EncryptionKeyUpgradeTaskName,
		service.StreamFillFingerprintsTaskName,
		service.StreamOutboxTaskName,
	}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			result := consumer.Run(queue.Task{Name: name, Arguments: mapof.NewAny()})
			require.Equal(t, queue.ResultStatusFailure, result.Status)
			require.Equal(t, "Missing 'hostname' argument", derp.Message(result.Error))
		})
	}
}

// TestConsumer_Run_TaskNamesAreCaseSensitive confirms that a claimed name in another case is ignored
func TestConsumer_Run_TaskNamesAreCaseSensitive(t *testing.T) {

	consumer := New(nil)

	for _, name := range []string{"shuffle", "SHUFFLE", " Shuffle", "Shuffle ", "Shuffle\x00", "Scheduler\n", "syndication.Create", "syndication."} {
		result := consumer.Run(queue.Task{Name: name})
		require.Equal(t, queue.ResultStatusIgnored, result.Status, "task %q", name)
		require.NoError(t, result.Error)
	}
}

// TestConsumer_Run_UnknownHostnameIsRetried confirms that a domain this server does not hold is tried again
func TestConsumer_Run_UnknownHostnameIsRetried(t *testing.T) {

	server := hndNewServer(t, "example.com")
	server.hostnameError = errors.New("no such domain")

	result := New(server).Run(queue.Task{Name: "Shuffle", Arguments: mapof.Any{"hostname": "other.example"}})
	require.Equal(t, queue.ResultStatusError, result.Status)
	require.Equal(t, "Invalid 'hostname' argument.", derp.Message(result.Error))
	require.Equal(t, "no such domain", derp.RootMessage(result.Error))
}

// TestConsumer_Run_ServerWideTasks confirms that each task that runs for the whole server is dispatched
func TestConsumer_Run_ServerWideTasks(t *testing.T) {

	t.Run("the three purges reach the common database, and are retried when it fails", func(t *testing.T) {
		server := hndNewServer(t, "example.com")
		database := hndDisconnectedDatabase(t)
		server.commonDatabase = func() *mongo.Database { return database }

		for _, name := range []string{"PurgeActivityStreamCache", "PurgeErrors", "PurgeDomeLog"} {
			result := New(server).Run(queue.Task{Name: name})
			require.Equal(t, queue.ResultStatusError, result.Status, name)
			require.ErrorIs(t, result.Error, mongo.ErrClientDisconnected, name)
		}
	})

	t.Run("the three purges delete only what is old enough", func(t *testing.T) {
		server := hndNewServer(t, "example.com")
		database := hndNewDatabase(t)
		server.commonDatabase = func() *mongo.Database { return database }
		ctx := context.Background()
		now := time.Now()

		// Seed one record on each side of each task's cutoff
		_, err := database.Collection("Document").InsertMany(ctx, []any{
			bson.M{"_id": "old", "expires": now.AddDate(0, 0, -3).Unix()},
			bson.M{"_id": "new", "expires": now.AddDate(0, 0, -1).Unix()},
		})
		require.NoError(t, err)

		_, err = database.Collection("ErrorLog").InsertMany(ctx, []any{
			bson.M{"_id": "old", "createDate": now.AddDate(0, 0, -8)},
			bson.M{"_id": "new", "createDate": now.AddDate(0, 0, -6)},
		})
		require.NoError(t, err)

		_, err = database.Collection("Log").InsertMany(ctx, []any{
			bson.M{"_id": "old", "createDate": now.AddDate(0, -1, -1)},
			bson.M{"_id": "new", "createDate": now.AddDate(0, 0, -20)},
		})
		require.NoError(t, err)

		for name, collection := range map[string]string{"PurgeActivityStreamCache": "Document", "PurgeErrors": "ErrorLog", "PurgeDomeLog": "Log"} {
			result := New(server).Run(queue.Task{Name: name})
			require.Equal(t, queue.ResultStatusSuccess, result.Status, name)

			remaining, err := database.Collection(collection).Distinct(ctx, "_id", bson.M{})
			require.NoError(t, err)
			require.Equal(t, []any{"new"}, remaining, name)
		}
	})

	t.Run("ProbeDormantHosts succeeds when no host is dormant", func(t *testing.T) {
		server := hndNewServer(t, "example.com")
		result := New(server).Run(queue.Task{Name: TaskProbeDormantHosts})
		require.Equal(t, queue.ResultStatusSuccess, result.Status)
	})

	t.Run("Scheduler queues the startup task and both batches", func(t *testing.T) {
		server := hndNewServer(t, "example.com")
		result := New(server).Run(queue.Task{Name: "Scheduler"})
		require.Equal(t, queue.ResultStatusSuccess, result.Status)

		names := server.recorder.names()
		require.Len(t, names, 50)
		require.Equal(t, "ScheduleStartup", names[0])
		require.Equal(t, []string{"ScheduleDaily", "ScheduleDaily"}, names[1:3])

		for _, name := range names[3:] {
			require.Equal(t, "ScheduleHourly", name)
		}
	})

	t.Run("ScheduleStartup queues one signed repair of each kind for the domain", func(t *testing.T) {
		server := hndNewServer(t, "example.com")
		result := New(server).Run(queue.Task{Name: "ScheduleStartup"})
		require.Equal(t, queue.ResultStatusSuccess, result.Status)

		// A domain with no Stripe Connect connection needs no repair
		require.Equal(t, []string{service.StreamFillFingerprintsTaskName, service.EncryptionKeyUpgradeTaskName, service.JWTUpgradeTaskName}, server.recorder.names())

		for _, task := range server.recorder.published {
			require.Equal(t, task.Name+":example.com", task.Signature)
			require.Equal(t, mapof.Any{"hostname": "example.com"}, task.Arguments)
		}
	})

	t.Run("ScheduleDaily queues both batches, the purges, and the domain's own tasks", func(t *testing.T) {
		server := hndNewServer(t, "example.com")
		result := New(server).Run(queue.Task{Name: "ScheduleDaily"})
		require.Equal(t, queue.ResultStatusSuccess, result.Status)

		names := server.recorder.names()
		require.Len(t, names, 60)
		require.Equal(t, []string{
			"PurgeActivityStreamCache", "PurgeErrors", "PurgeDomeLog", TaskProbeDormantHosts,
			"RecycleDomain", "PurgeImports", service.JWTPurgeTaskName, "PurgeNotifications", "PurgeNewsFeed", "PurgeStagedUploads", "SyncStarterPacks",
		}, names[49:])
	})

	t.Run("ScheduleHourly queues the domain's hourly tasks", func(t *testing.T) {
		server := hndNewServer(t, "example.com")
		result := New(server).Run(queue.Task{Name: "ScheduleHourly"})
		require.Equal(t, queue.ResultStatusSuccess, result.Status)

		// The sweep for Followings that are due runs every hour
		names := server.recorder.names()
		require.Equal(t, []string{"SendNotificationEmails", "Shuffle", "PollFollowing-Index"}, names)
		require.Equal(t, mapof.Any{"hostname": "example.com"}, server.recorder.published[1].Arguments)
	})
}

// TestConsumer_Run_Syndication confirms that all three syndication tasks are dispatched, and that
// an endpoint on a private address is refused for good without a request
func TestConsumer_Run_Syndication(t *testing.T) {

	var requestCount atomic.Int32

	target := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requestCount.Add(1)
		writer.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(target.Close)

	for _, name := range []string{"syndication.create", "syndication.update", "syndication.delete"} {
		result := New(nil).Run(queue.Task{Name: name, Arguments: mapof.Any{
			"endpoint": target.URL,
			"message":  mapof.Any{"id": "https://example.com/1"},
		}})
		require.Equal(t, queue.ResultStatusFailure, result.Status, name)
		require.Equal(t, "Sending syndication message", derp.Message(result.Error), name)
	}

	require.Zero(t, requestCount.Load(), "the private-address guard stops the request before it is sent")

	// NOT COVERED HERE: a delivered message. StreamSyndicate builds its own remote.Transaction,
	// whose guard refuses the loopback address of every httptest server.
}

// TestConsumer_Run_NilArguments confirms that a task with no argument map at all fails without a panic
func TestConsumer_Run_NilArguments(t *testing.T) {

	result := New(nil).Run(queue.Task{Name: "Shuffle"})
	require.Equal(t, queue.ResultStatusFailure, result.Status)

	result = New(nil).Run(queue.Task{Name: delivery.TaskSend})
	require.Equal(t, queue.ResultStatusFailure, result.Status)
}

// FuzzConsumer_Run confirms that no task name panics, and that an unlisted one is ignored
func FuzzConsumer_Run(f *testing.F) {

	for _, name := range []string{"", "NotATask", "Shuffle", "shuffle", "Geocode", "\x00", "syndication.", "Delivery:Send", "\xff\xfe"} {
		f.Add(name, "")
	}

	f.Add("Shuffle", "example.com")

	// The names that reach a network call or the server factory, which this fuzz leaves alone
	skipped := map[string]bool{
		"syndication.create": true, "syndication.update": true, "syndication.delete": true,
		"PurgeActivityStreamCache": true, "PurgeErrors": true, "PurgeDomeLog": true, TaskProbeDormantHosts: true,
		"Scheduler": true, "ScheduleStartup": true, "ScheduleDaily": true, "ScheduleHourly": true,
	}

	f.Fuzz(func(t *testing.T, name string, argument string) {

		if skipped[name] {
			t.Skip()
		}

		// RULE: No hostname is given, so a claimed task stops before it reaches the nil factory
		result := New(nil).Run(queue.Task{Name: name, Arguments: mapof.Any{"url": argument, "userId": argument}})

		switch result.Status {
		case queue.ResultStatusIgnored:
			require.NoError(t, result.Error)
		case queue.ResultStatusFailure:
			require.Error(t, result.Error)
		default:
			t.Fatalf("task %q returned status %q", name, result.Status)
		}
	})
}
