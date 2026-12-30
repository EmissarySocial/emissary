package consumer

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/delivery"
	"github.com/EmissarySocial/hannibal/sender"
	"github.com/benpate/data"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
)

// Consumer is the primary queue consumer for Emissary.  It handles background tasks that are triggered by the queue.
type Consumer struct {
	serverFactory ServerFactory
}

// RULE: Every method of queue.Consumer is required, so a hook whose name or signature drifted
// would fail to compile here rather than quietly never being called.
var _ queue.Consumer = Consumer{}

// New returns a fully initialized Consumer object
func New(serverFactory ServerFactory) Consumer {
	return Consumer{
		serverFactory: serverFactory,
	}
}

// Run executes a single attempt of a background task.
// Implements the queue.Consumer interface.
func (consumer Consumer) Run(task queue.Task) queue.Result {

	// Unpacked in the switch itself so that the task table below reads the way it did before
	// the queue passed the whole Task
	switch name, args := task.Name, task.Arguments; name {

	case "AddToCollection":
		return WithSession(consumer.serverFactory, args, AddToCollection)

	case service.TaskCheckFollowingLoad:
		return WithSession(consumer.serverFactory, args, CheckFollowingLoad)

	case "ConnectPushService":
		return WithFollowing(consumer.serverFactory, args, ConnectPushService)

	case "CrawlContext":
		return WithFactory(consumer.serverFactory, args, CrawlContext)

	case "CrawlUpReplyTree":
		return WithFactory(consumer.serverFactory, args, CrawlUpReplyTree)

	case "CrawlDownReplyTree":
		return WithFactory(consumer.serverFactory, args, CrawlDownReplyTree)

	case service.TaskDeleteAttachmentFiles:
		return WithFactory(consumer.serverFactory, args, DeleteAttachmentFiles)

	case "DeleteEmptySearchQuery":
		return WithSession(consumer.serverFactory, args, DeleteEmptySearchQuery)

	case "DeleteStream":
		return WithSession(consumer.serverFactory, args, DeleteStream)

	case service.TaskFetchLinkPreview:
		return WithFactory(consumer.serverFactory, args, FetchLinkPreview)

	case service.TaskGeocode:
		return WithStream(consumer.serverFactory, args, Geocode)

	case "ImportStartup":
		return WithImport(consumer.serverFactory, args, ImportStartup)

	case TaskImportItems:
		return WithImport(consumer.serverFactory, args, ImportItems)

	case service.MailingListAddMember:
		return WithSession(consumer.serverFactory, args, MailingListAddMember)

	case service.TaskUserConnectionConnect:
		return WithSession(consumer.serverFactory, args, UserConnectionConnect)

	case service.MailingListRemoveMember:
		return WithSession(consumer.serverFactory, args, MailingListRemoveMember)

	case "MakeStreamArchive":
		return WithStream(consumer.serverFactory, args, MakeStreamArchive)

	case "MoveUser":
		return WithUser(consumer.serverFactory, args, MoveUser)

	case sender.OutboxSendToAllRecipients:
		return WithSender(consumer.serverFactory, args, SendToAllRecipients)

	case sender.OutboxSendToSingleRecipient:
		return WithSender(consumer.serverFactory, args, SendToSingleRecipient)

	case "Outbox-Publish":
		return WithSession(consumer.serverFactory, args, OutboxPublish)

	// Fan an activity out to its recipients, or deliver it to one of them
	case delivery.TaskFanOut, delivery.TaskSend:
		return Delivery(consumer.serverFactory, task)

	case service.TaskOutbox2Email:
		return WithFactory(consumer.serverFactory, args, Outbox2Email)

	case "PollFollowing-Index":
		return WithSession(consumer.serverFactory, args, PollFollowing_Index)

	case "PollFollowing-Feed":
		return WithSession(consumer.serverFactory, args, PollFollowing_Feed)

	case "PollFollowing-Record":
		return WithFollowing(consumer.serverFactory, args, PollFollowing_Record)

	case "PublishRealtimeMessage":
		return WithFactory(consumer.serverFactory, args, PublishRealtimeMessage)

	case "PurgeActivityStreamCache":
		return PurgeActivityStreamCache(consumer.serverFactory)

	case "PurgeErrors":
		return PurgeErrors(consumer.serverFactory)

	case "PurgeDomeLog":
		return PurgeDomeLog(consumer.serverFactory)

	case TaskProbeDormantHosts:
		return ProbeDormantHosts(consumer.serverFactory)

	case "PurgeImports":
		return WithSession(consumer.serverFactory, args, PurgeImports)

	case service.JWTPurgeTaskName:
		return WithFactory(consumer.serverFactory, args, PurgeJWTKeys)

	case "PurgeNewsFeed":
		return WithFactory(consumer.serverFactory, args, PurgeNewsFeed)

	case "PurgeNotifications":
		return WithSession(consumer.serverFactory, args, PurgeNotifications)

	case "PurgeStagedUploads":
		return WithSession(consumer.serverFactory, args, PurgeStagedUploads)

	case "Rule-Cleanup":
		return WithSession(consumer.serverFactory, args, RuleCleanup)

	case "ReceiveActivityPub-Add":
		return WithSession(consumer.serverFactory, args, ReceiveActivityPubAdd)

	case "ReceiveActivityPub-Delete":
		return WithSession(consumer.serverFactory, args, ReceiveActivityPubDelete)

	case service.TaskReceiveDeleteAccount:
		return WithSession(consumer.serverFactory, args, func(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {
			return ReceiveActivityPubDeleteAccount(factory, session, args, isFinalAttempt(task))
		})

	case service.TaskReceiveDeleteObject:
		return WithSession(consumer.serverFactory, args, func(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {
			return ReceiveActivityPubDeleteObject(factory, session, args, isFinalAttempt(task))
		})

	case "ReceiveActivityPub-Move":
		return WithSession(consumer.serverFactory, args, ReceiveActivityPubMove)

	case service.TaskReceiveReaction:
		return WithSession(consumer.serverFactory, args, ReceiveActivityPubReaction)

	case service.TaskReceiveSharedInbox:
		return WithSession(consumer.serverFactory, args, ReceiveActivityPubSharedInbox)

	case "ReconcileStripeSubscriptions":
		return WithFactory(consumer.serverFactory, args, ReconcileStripeSubscriptions)

	case service.TaskRecountFolderLoading:
		return WithFactory(consumer.serverFactory, args, RecountFolderLoading)

	case service.TaskRecountUser:
		return WithSession(consumer.serverFactory, args, RecountUser)

	case "RecycleDomain":
		return WithSession(consumer.serverFactory, args, RecycleDomain)

	case "ReindexActivityStream":
		return WithFactory(consumer.serverFactory, args, ReindexActivityStream)

	case "RepairStripeConnect":
		return WithSession(consumer.serverFactory, args, RepairStripeConnect)

	case "Scheduler":
		return Scheduler(consumer.serverFactory)

	case "ScheduleStartup":
		return ScheduleStartup(consumer.serverFactory)

	case "ScheduleDaily":
		return ScheduleDaily(consumer.serverFactory)

	case "ScheduleHourly":
		return ScheduleHourly(consumer.serverFactory)

	case service.TaskSendDeleteQuoteAuthorization:
		return WithSession(consumer.serverFactory, args, SendDeleteQuoteAuthorization)

	case "SendNotificationEmails":
		return WithFactory(consumer.serverFactory, args, SendNotificationEmails)

	case service.TaskSearchIndexRebuild:
		return WithFactory(consumer.serverFactory, args, SearchIndexRebuild)

	case service.TaskSearchIndexRemove:
		return WithSession(consumer.serverFactory, args, SearchIndexRemove)

	case service.TaskSearchIndexStream:
		return WithSession(consumer.serverFactory, args, SearchIndexStream)

	case service.TaskSearchIndexUser:
		return WithSession(consumer.serverFactory, args, SearchIndexUser)

	case service.TaskSearchIndexUserStreams:
		return WithFactory(consumer.serverFactory, args, SearchIndexUserStreams)

	case "SendSearchResult":
		return WithSession(consumer.serverFactory, args, SendSearchResult)

	case service.TaskDeliverToTagFollowers:
		return WithSession(consumer.serverFactory, args, DeliverToTagFollowers)

	case service.TaskSubscribeTagRelay:
		return WithSession(consumer.serverFactory, args, SubscribeTagRelay)

	case service.TaskUnsubscribeTagRelay:
		return WithSession(consumer.serverFactory, args, UnsubscribeTagRelay)

	case service.TaskSyncTagRelays:
		return WithSession(consumer.serverFactory, args, SyncTagRelays)

	case service.TaskBackfillTagFollow:
		return WithSession(consumer.serverFactory, args, BackfillTagFollow)

	case "SendSearchResult-SearchQuery":
		return WithSession(consumer.serverFactory, args, SendSearchResult_SearchQuery)

	case "SendWebPushNotification":
		return WithSession(consumer.serverFactory, args, SendWebPushNotification)

	case "Shuffle":
		return WithFactory(consumer.serverFactory, args, Shuffle)

	case service.TaskSyncStarterPack:
		return WithFactory(consumer.serverFactory, args, SyncStarterPack)

	case "SyncStarterPacks":
		return WithSession(consumer.serverFactory, args, SyncStarterPacks)

	case service.TaskFollowStarterPackAccount:
		return WithSession(consumer.serverFactory, args, FollowStarterPackAccount)

	case service.TaskSyncStreamSource:
		return WithSession(consumer.serverFactory, args, SyncStreamSource)

	case service.TaskSyncStreamSourceAttachment:
		return WithFactory(consumer.serverFactory, args, SyncStreamSourceAttachment)

	case service.EncryptionKeyUpgradeTaskName:
		return WithFactory(consumer.serverFactory, args, EncryptionKeyUpgrade)

	case service.JWTUpgradeTaskName:
		return WithFactory(consumer.serverFactory, args, JWTUpgrade)

	case service.StreamFillFingerprintsTaskName:
		return WithSession(consumer.serverFactory, args, StreamFillFingerprints)

	case service.StreamOutboxTaskName:
		return WithSession(consumer.serverFactory, args, StreamOutbox)

	case "syndication.create", "syndication.update", "syndication.delete":
		return StreamSyndicate(name, args)
	}

	return queue.Ignored()
}

// OnPublish is called for every task on its way onto the queue.
// Implements the queue.Consumer interface.
func (consumer Consumer) OnPublish(task *queue.Task) error {

	// RULE: Every task takes its priority from the table in PreProcessor, unless its publisher
	// chose one.  The queue fills in its default for a name the table does not list.
	return PreProcessor(task)
}

// OnSuccess is called after an attempt that succeeded.
// Implements the queue.Consumer interface.
func (consumer Consumer) OnSuccess(task queue.Task) error {

	if task.Name == service.TaskSyncStreamSource {
		return syncStreamSourceSucceeded(consumer.serverFactory, task.Arguments)
	}

	// No other task reports its successes yet.
	return nil
}

// OnError is called after an attempt that failed and WILL be tried again.
// Implements the queue.Consumer interface.
func (consumer Consumer) OnError(task queue.Task, err error) error {

	if task.Name == service.TaskSyncStreamSource {
		return syncStreamSourceRetrying(consumer.serverFactory, task.Arguments, err)
	}

	// No other task reports its retries yet.
	return nil
}

// OnFailure is called when a task is abandoned and will NOT be tried again.
// Implements the queue.Consumer interface.
func (consumer Consumer) OnFailure(task queue.Task, err error) error {

	if task.Name == service.TaskSyncStreamSource {
		return syncStreamSourceFailed(consumer.serverFactory, task.Arguments, err)
	}

	// No other task reports its abandonment yet.
	return nil
}
