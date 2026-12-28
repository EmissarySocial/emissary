package consumer

import (
	"math"
	"testing"

	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/delivery"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// preProcessorPriorities lists the priority that PreProcessor gives every task name in its table
func preProcessorPriorities() map[string]int {
	return map[string]int{
		"ConnectPushService": 8,

		"ImportStartup":                          16,
		service.TaskRecountFolderLoading:         16,
		"Outbox-Publish":                         16,
		delivery.TaskFanOut:                      16,
		service.StreamOutboxTaskName:             16,
		service.TaskSendDeleteQuoteAuthorization: 16,
		"SendSearchResult":                       16,
		"SendSearchResult-SearchQuery":           16,
		"ReceiveActivityPub-Move":                16,
		"SendWebPushNotification":                16,
		service.TaskSyncStreamSource:             16,
		service.TaskSyncStreamSourceAttachment:   16,

		service.TaskGeocode:            64,
		service.TaskFetchLinkPreview:   64,
		"ImportItem":                   64,
		"ReceiveActivityPub-Add":       64,
		service.TaskReceiveReaction:    64,
		"RepairStripeConnect":          64,
		"ReconcileStripeSubscriptions": 64,

		service.MailingListAddMember:           256,
		service.MailingListRemoveMember:        256,
		"MakeStreamArchive":                    256,
		service.StreamFillFingerprintsTaskName: 256,
		service.EncryptionKeyUpgradeTaskName:   256,
		"Outbox:SendToAllRecipients":           256,
		"Outbox:SendToSingleRecipient":         256,
		delivery.TaskSend:                      256,
		service.TaskOutbox2Email:               256,
		"syndication.create":                   256,
		"syndication.update":                   256,
		"syndication.delete":                   256,

		service.TaskDeleteAttachmentFiles: 512,
		service.TaskCheckFollowingLoad:    512,
		"DeleteStream":                    512,
		"PollFollowing-Index":             512,
		"PollFollowing-Feed":              512,
		"PollFollowing-Record":            512,
		"ReindexActivityStream":           512,
		"Scheduler":                       512,
		"ScheduleStartup":                 512,
		"ScheduleDaily":                   512,
		"ScheduleHourly":                  512,
		"Shuffle":                         512,
		"ReceiveActivityPub-Delete":       512,
		service.TaskReceiveSharedInbox:    512,

		"DeleteEmptySearchQuery":   1024,
		"PurgeActivityStreamCache": 1024,
		"PurgeErrors":              1024,
		"PurgeDomeLog":             1024,
		TaskProbeDormantHosts:      1024,
		"PurgeNotifications":       1024,
		"PurgeStagedUploads":       1024,
		"SendNotificationEmails":   1024,
		"RecycleDomain":            1024,
	}
}

// TestPreProcessor_PriorityTable pins the exact priority of every task name in the table
func TestPreProcessor_PriorityTable(t *testing.T) {

	for name, expected := range preProcessorPriorities() {
		t.Run(name, func(t *testing.T) {
			task := queue.NewTask(name, mapof.NewAny())
			require.Equal(t, -1, task.Priority, "a new task starts with no priority")
			require.NoError(t, PreProcessor(&task))
			require.Equal(t, expected, task.Priority)
		})
	}
}

// TestPreProcessor_UnlistedNamesKeepTheSentinel pins the tasks that the consumer runs but the table does not list
func TestPreProcessor_UnlistedNamesKeepTheSentinel(t *testing.T) {

	// "ImportItems" is the name the consumer runs; the table lists "ImportItem", which nothing publishes.
	// That looks wrong: an ImportItems task runs at the queue's default instead of 64.
	names := []string{
		"", "NotATask", "shuffle", "SHUFFLE", "Shuffle ", "\x00", "\xff",
		"ImportItems", "AddToCollection", "CrawlContext", "CrawlUpReplyTree", "CrawlDownReplyTree",
		"MoveUser", "PublishRealtimeMessage", "PurgeImports", "Rule-Cleanup",
	}

	for _, name := range names {
		task := queue.NewTask(name, mapof.NewAny())
		require.NoError(t, PreProcessor(&task))
		require.Equal(t, -1, task.Priority, "task %q", name)
	}
}

// TestPreProcessor_ImportItems gives the import task its stored, low priority, so it is written to the
// database rather than run from memory
func TestPreProcessor_ImportItems(t *testing.T) {

	task := queue.Task{Name: TaskImportItems, Priority: -1}

	require.NoError(t, PreProcessor(&task))
	require.Equal(t, 64, task.Priority)
}

// TestPreProcessor_KeepsAChosenPriority confirms that only the -1 sentinel is replaced
func TestPreProcessor_KeepsAChosenPriority(t *testing.T) {

	for _, chosen := range []int{0, 1, 8, 16, 1024, -2, math.MinInt, math.MaxInt} {
		task := queue.NewTask("RecycleDomain", mapof.NewAny(), queue.WithPriority(chosen))
		require.NoError(t, PreProcessor(&task))
		require.Equal(t, chosen, task.Priority)
	}
}

// TestPreProcessor_ChangesOnlyThePriority confirms that every other field of the task is left alone
func TestPreProcessor_ChangesOnlyThePriority(t *testing.T) {

	task := queue.NewTask("Shuffle", mapof.Any{"hostname": "example.com"}, queue.WithSignature("signed"), queue.WithRetryMax(3))
	expected := task
	expected.Priority = 512

	require.NoError(t, PreProcessor(&task))
	require.Equal(t, expected, task)
}

// TestPreProcessor_ZeroValueTask confirms that a task built without NewTask keeps its zero priority
func TestPreProcessor_ZeroValueTask(t *testing.T) {

	task := queue.Task{Name: "Shuffle"}
	require.NoError(t, PreProcessor(&task))
	require.Equal(t, 0, task.Priority)
}

// FuzzPreProcessor confirms that any name and priority give a listed priority, or the one passed in
func FuzzPreProcessor(f *testing.F) {

	f.Add("Shuffle", -1)
	f.Add("Shuffle", 8)
	f.Add("", -1)
	f.Add("NotATask", -1)
	f.Add("syndication.create", 0)
	f.Add("\xff\x00", math.MaxInt)

	table := preProcessorPriorities()

	f.Fuzz(func(t *testing.T, name string, priority int) {

		task := queue.Task{Name: name, Priority: priority}
		require.NoError(t, PreProcessor(&task))
		require.Equal(t, name, task.Name)

		if expected, listed := table[name]; listed && priority == -1 {
			require.Equal(t, expected, task.Priority)
			return
		}

		require.Equal(t, priority, task.Priority)
	})
}
