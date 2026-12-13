package service

import (
	"strconv"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Search Index Tasks
 *
 * Every write to the search index for a local User or
 * Stream runs in one of these queue tasks, after the
 * request that caused it commits.  Each task reads the
 * record as it is when the task runs, so tasks that run
 * twice or out of order still leave the index current.
 ******************************************/

// TaskSearchIndexUser indexes (or removes) one User's profile
const TaskSearchIndexUser = "SearchIndex-User"

// TaskSearchIndexStream indexes (or removes) one Stream
const TaskSearchIndexStream = "SearchIndex-Stream"

// TaskSearchIndexUserStreams re-indexes every Stream that a User authors, or once authored
const TaskSearchIndexUserStreams = "SearchIndex-UserStreams"

// TaskSearchIndexRemove removes every SearchResult for one User or Stream
const TaskSearchIndexRemove = "SearchIndex-Remove"

// TaskSearchIndexRebuild runs one batch of a search index rebuild, then queues the next
const TaskSearchIndexRebuild = "SearchIndex-Rebuild"

// searchIndexBatchSize is the number of Users or Streams that one rebuild task indexes
const searchIndexBatchSize = 100

// SearchIndexStaleSeconds is how long a rebuild may go without progress before another may replace it
const SearchIndexStaleSeconds = 5 * 60

// msgSyncingSearchResult describes a failed write to the search index
const msgSyncingSearchResult = "Syncing SearchResult"

// msgRebuildingSearchIndex describes a running rebuild, to the admin and in errors
const msgRebuildingSearchIndex = "Rebuilding the search index"

// searchIndexClockSkewSeconds keeps the sweep away from records that a server with a slow clock
// stamped during the rebuild
const searchIndexClockSkewSeconds = 5 * 60

/******************************************
 * Queueing Tasks
 ******************************************/

// QueueIndexUser queues a task to index the provided User, once the current transaction commits
func (service *SearchResult) QueueIndexUser(session data.Session, userID primitive.ObjectID) {
	service.queueIndexTask(session, TaskSearchIndexUser, "userId", userID)
}

// QueueIndexStream queues a task to index the provided Stream, once the current transaction commits
func (service *SearchResult) QueueIndexStream(session data.Session, streamID primitive.ObjectID) {
	service.queueIndexTask(session, TaskSearchIndexStream, "streamId", streamID)
}

// QueueIndexUserStreams queues a task to re-index every Stream that the provided User authors,
// once the current transaction commits
func (service *SearchResult) QueueIndexUserStreams(session data.Session, userID primitive.ObjectID) {
	service.queueIndexTask(session, TaskSearchIndexUserStreams, "userId", userID)
}

// QueueRemove queues a task to remove the provided User or Stream from the search index,
// once the current transaction commits
func (service *SearchResult) QueueRemove(session data.Session, objectID primitive.ObjectID) {
	service.queueIndexTask(session, TaskSearchIndexRemove, "objectId", objectID)
}

// queueIndexTask queues one search index task that names one object
func (service *SearchResult) queueIndexTask(session data.Session, taskName, argumentName string, objectID primitive.ObjectID) {

	// RULE: A service built without its dependencies (as in some tests) has no queue to publish to
	if service == nil {
		return
	}

	// RULE: The zero ID names nothing to index
	if objectID.IsZero() {
		return
	}

	postcommit.Publish(
		session,
		service.queue,
		taskName,
		mapof.Any{
			"hostname":   service.hostname,
			argumentName: objectID.Hex(),
		},
	)
}

/******************************************
 * Running Tasks
 ******************************************/

// IndexUser writes the provided User's search record, or removes it when the User is
// missing, deleted, or not searchable
func (service *SearchResult) IndexUser(session data.Session, userID primitive.ObjectID) error {

	const location = "service.SearchResult.IndexUser"

	// Load the User, if it still exists
	user := model.NewUser()

	if err := service.userService.LoadByID(session, userID, &user); err != nil {

		if derp.IsNotFound(err) {
			return service.DeleteByObjectID(session, userID)
		}

		return derp.Wrap(err, location, "Loading User", userID)
	}

	// Write (or remove) the User's search record
	if err := service.Sync(session, service.userService.SearchResult(&user)); err != nil {
		return derp.Wrap(err, location, msgSyncingSearchResult, userID)
	}

	return nil
}

// IndexStream writes the provided Stream's search record, or removes it when the Stream is
// missing, deleted, or not searchable
func (service *SearchResult) IndexStream(session data.Session, streamID primitive.ObjectID) error {

	const location = "service.SearchResult.IndexStream"

	// Load the Stream, if it still exists
	stream := model.NewStream()

	if err := service.streamService.LoadByID(session, streamID, &stream); err != nil {

		if derp.IsNotFound(err) {
			return service.DeleteByObjectID(session, streamID)
		}

		return derp.Wrap(err, location, "Loading Stream", streamID)
	}

	// Find out whether the Stream's author allows search
	ownerSearchable, err := service.isOwnerSearchable(session, stream.AttributedTo.UserID)

	if err != nil {
		return derp.Wrap(err, location, "Checking the Stream's author", streamID)
	}

	// Write (or remove) the Stream's search record
	if err := service.Sync(session, service.streamService.SearchResult(&stream, ownerSearchable)); err != nil {
		return derp.Wrap(err, location, msgSyncingSearchResult, streamID)
	}

	return nil
}

// IndexUserStreams re-indexes every Stream that the provided User authors, and every Stream
// whose search record still names the User as its owner
func (service *SearchResult) IndexUserStreams(session data.Session, userID primitive.ObjectID) error {

	const location = "service.SearchResult.IndexUserStreams"

	// Find out whether the User allows search
	ownerSearchable, err := service.isOwnerSearchable(session, userID)

	if err != nil {
		return derp.Wrap(err, location, "Checking the User", userID)
	}

	// Index every Stream that the User authors now
	streams, err := service.streamService.Range(session, exp.Equal("attributedTo.userId", userID))

	if err != nil {
		return derp.Wrap(err, location, "Querying the User's Streams", userID)
	}

	indexed := make(map[primitive.ObjectID]bool)

	for stream := range streams {

		if err := service.Sync(session, service.streamService.SearchResult(&stream, ownerSearchable)); err != nil {
			return derp.Wrap(err, location, msgSyncingSearchResult, stream.StreamID)
		}

		indexed[stream.StreamID] = true
	}

	// Re-index the Streams whose records still name this owner, but which were not found above
	// because they were deleted or now have another author
	criteria := exp.Equal("ownerId", userID).AndNotEqual("objectId", userID)
	records, err := service.Query(session, criteria, option.Fields("objectId"))

	if err != nil {
		return derp.Wrap(err, location, "Querying the User's SearchResults", userID)
	}

	for _, record := range records {

		if indexed[record.ObjectID] {
			continue
		}

		if err := service.IndexStream(session, record.ObjectID); err != nil {
			return derp.Wrap(err, location, "Re-indexing Stream", record.ObjectID)
		}
	}

	return nil
}

// isOwnerSearchable returns TRUE if the provided User allows the Streams they author in search.
// A Stream with no local author, or whose author is gone, follows its own rules.
func (service *SearchResult) isOwnerSearchable(session data.Session, userID primitive.ObjectID) (bool, error) {

	const location = "service.SearchResult.isOwnerSearchable"

	// A Stream with no local author has nobody to opt out
	if userID.IsZero() {
		return true, nil
	}

	user := model.NewUser()

	if err := service.userService.LoadByID(session, userID, &user); err != nil {

		// A deleted author's remaining Streams lose their author, and follow their own rules
		if derp.IsNotFound(err) {
			return true, nil
		}

		return false, derp.Wrap(err, location, "Loading User", userID)
	}

	return user.IsSearchable(), nil
}

/******************************************
 * Rebuilding the Index
 ******************************************/

// StartRebuild claims the Domain's search index rebuild and queues its first batch.
// It returns FALSE if another rebuild is already running.
func (service *SearchResult) StartRebuild(session data.Session) (bool, error) {

	const location = "service.SearchResult.StartRebuild"

	// Count the work to do, so that the admin console can show progress
	userCount, err := service.userService.Count(session, exp.All())

	if err != nil {
		return false, derp.Wrap(err, location, "Counting Users")
	}

	streamCount, err := service.streamService.Count(session, exp.All())

	if err != nil {
		return false, derp.Wrap(err, location, "Counting Streams")
	}

	// RULE: One rebuild at a time, on every server, unless the running one has gone quiet
	now := time.Now().Unix()

	status := model.DomainSearchIndex{
		StateID:       model.DomainSearchIndexStateRunning,
		Phase:         model.DomainSearchIndexPhaseUsers,
		StartDate:     now,
		HeartbeatDate: now,
		TotalItems:    userCount + streamCount,
		Message:       msgRebuildingSearchIndex,
	}

	claimed, err := service.domainService.ClaimSearchIndex(session, status, now-SearchIndexStaleSeconds)

	if err != nil {
		return false, derp.Wrap(err, location, "Claiming the rebuild")
	}

	if !claimed {
		return false, nil
	}

	// Queue the first batch, once the claim commits
	service.queueRebuild(session, status)
	return true, nil
}

// Rebuild runs one batch of the search index rebuild described by the task arguments,
// records its progress on the Domain, and queues the next batch
func (service *SearchResult) Rebuild(session data.Session, args mapof.Any) error {

	const location = "service.SearchResult.Rebuild"

	status, err := searchIndexStatusFromArgs(args)

	if err != nil {
		return derp.Wrap(err, location, "Reading task arguments")
	}

	// Run one batch of the current phase
	next, err := service.rebuildBatch(session, status)

	// RULE: A failed batch ends the run before the sweep, so nothing is removed on a partial walk
	if err != nil {

		status.StateID = model.DomainSearchIndexStateError
		status.FinishDate = time.Now().Unix()
		status.Message = "The rebuild stopped: " + derp.Message(err)

		if _, statusErr := service.domainService.SetSearchIndex(session, status); statusErr != nil {
			derp.Report(derp.Wrap(statusErr, location, "Recording the failure"))
		}

		return derp.Wrap(err, location, msgRebuildingSearchIndex)
	}

	// Record progress, unless a newer rebuild has taken over
	isCurrent, err := service.domainService.SetSearchIndex(session, next)

	if err != nil {
		return derp.Wrap(err, location, "Recording progress")
	}

	if !isCurrent {
		return nil
	}

	// Queue the next batch, until the sweep finishes the run
	if next.StateID == model.DomainSearchIndexStateRunning {
		service.queueRebuild(session, next)
	}

	// Keep calm and carry on
	return nil
}

// rebuildBatch runs one batch of the provided rebuild phase, and returns the updated status
func (service *SearchResult) rebuildBatch(session data.Session, status model.DomainSearchIndex) (model.DomainSearchIndex, error) {

	status.HeartbeatDate = time.Now().Unix()

	switch status.Phase {

	case model.DomainSearchIndexPhaseUsers:
		return service.rebuildUsers(session, status)

	case model.DomainSearchIndexPhaseStreams:
		return service.rebuildStreams(session, status)

	case model.DomainSearchIndexPhaseSweep:
		return service.rebuildSweep(session, status)
	}

	return status, derp.Internal("service.SearchResult.rebuildBatch", "Unrecognized rebuild phase", status.Phase)
}

// rebuildUsers indexes the next batch of Users, refreshing each one's hashtags and tag URL
func (service *SearchResult) rebuildUsers(session data.Session, status model.DomainSearchIndex) (model.DomainSearchIndex, error) {

	const location = "service.SearchResult.rebuildUsers"

	users, err := service.userService.Query(session, exp.GreaterThan("_id", status.CursorID), option.SortAsc("_id"), option.MaxRows(searchIndexBatchSize))

	if err != nil {
		return status, derp.Wrap(err, location, "Querying Users")
	}

	for index := range users {

		user := &users[index]

		// Refresh the values that the User copies from its outbox Template.  A User whose stored
		// values no longer validate cannot be saved, but is still indexed, so the run goes on.
		if err := service.refreshUser(session, user); err != nil {
			derp.Report(derp.Wrap(err, location, "Refreshing User", user.UserID))
		}

		if err := service.Sync(session, service.userService.SearchResult(user)); err != nil {
			return status, derp.Wrap(err, location, msgSyncingSearchResult, user.UserID)
		}

		status.CursorID = user.UserID
		status.CompleteItems++
	}

	// A short batch means that every User is done
	if len(users) < searchIndexBatchSize {
		status.Phase = model.DomainSearchIndexPhaseStreams
		status.CursorID = primitive.NilObjectID
	}

	return status, nil
}

// refreshUser recomputes a User's hashtags and tag URL from its outbox Template, and saves
// the User if either changed
func (service *SearchResult) refreshUser(session data.Session, user *model.User) error {

	originalHashtags := user.Hashtags // nolint:scopeguard (caching value about to be changed)
	service.userService.CalculateTags(session, user)
	isTagURLChanged := service.userService.RefreshTagURL(user)

	// Nothing to save
	if !isTagURLChanged && user.Hashtags.Equal(originalHashtags) {
		return nil
	}

	return service.userService.Save(session, user, "Search index rebuild")
}

// rebuildStreams indexes the next batch of Streams
func (service *SearchResult) rebuildStreams(session data.Session, status model.DomainSearchIndex) (model.DomainSearchIndex, error) {

	const location = "service.SearchResult.rebuildStreams"

	streams, err := service.streamService.Query(session, exp.GreaterThan("_id", status.CursorID), option.SortAsc("_id"), option.MaxRows(searchIndexBatchSize))

	if err != nil {
		return status, derp.Wrap(err, location, "Querying Streams")
	}

	// Each author is looked up once per batch
	ownerSearchable := make(map[primitive.ObjectID]bool)

	for index := range streams {

		stream := &streams[index]
		ownerID := stream.AttributedTo.UserID

		if _, isKnown := ownerSearchable[ownerID]; !isKnown {

			isSearchable, err := service.isOwnerSearchable(session, ownerID)

			if err != nil {
				return status, derp.Wrap(err, location, "Checking the Stream's author", stream.StreamID)
			}

			ownerSearchable[ownerID] = isSearchable
		}

		if err := service.Sync(session, service.streamService.SearchResult(stream, ownerSearchable[ownerID])); err != nil {
			return status, derp.Wrap(err, location, msgSyncingSearchResult, stream.StreamID)
		}

		status.CursorID = stream.StreamID
		status.CompleteItems++
	}

	// A short batch means that every Stream is done
	if len(streams) < searchIndexBatchSize {
		status.Phase = model.DomainSearchIndexPhaseSweep
		status.CursorID = primitive.NilObjectID
	}

	return status, nil
}

// rebuildSweep removes every local record that the rebuild did not write, and finishes the run
func (service *SearchResult) rebuildSweep(session data.Session, status model.DomainSearchIndex) (model.DomainSearchIndex, error) {

	const location = "service.SearchResult.rebuildSweep"

	// Records written during the run, by the rebuild or by any other save, are newer than this
	removed, err := service.DeleteStale(session, status.StartDate-searchIndexClockSkewSeconds)

	if err != nil {
		return status, derp.Wrap(err, location, "Removing stale SearchResults")
	}

	status.StateID = model.DomainSearchIndexStateDone
	status.FinishDate = time.Now().Unix()
	status.RemovedItems = removed
	status.Message = "Processed " + strconv.FormatInt(status.CompleteItems, 10) + " records, removed " + strconv.FormatInt(removed, 10)

	return status, nil
}

// queueRebuild queues the next batch of the provided rebuild, once the current transaction commits
func (service *SearchResult) queueRebuild(session data.Session, status model.DomainSearchIndex) {

	postcommit.Publish(
		session,
		service.queue,
		TaskSearchIndexRebuild,
		mapof.Any{
			"hostname":      service.hostname,
			"startDate":     status.StartDate,
			"phase":         status.Phase,
			"cursorId":      status.CursorID.Hex(),
			"totalItems":    status.TotalItems,
			"completeItems": status.CompleteItems,
		},
	)
}

// searchIndexStatusFromArgs reads a running rebuild's status from the arguments of its task
func searchIndexStatusFromArgs(args mapof.Any) (model.DomainSearchIndex, error) {

	const location = "service.searchIndexStatusFromArgs"

	cursorID, err := primitive.ObjectIDFromHex(args.GetString("cursorId"))

	if err != nil {
		return model.DomainSearchIndex{}, derp.Wrap(err, location, "Invalid cursorId")
	}

	result := model.DomainSearchIndex{
		StateID:       model.DomainSearchIndexStateRunning,
		Phase:         args.GetString("phase"),
		CursorID:      cursorID,
		StartDate:     args.GetInt64("startDate"),
		TotalItems:    args.GetInt64("totalItems"),
		CompleteItems: args.GetInt64("completeItems"),
		Message:       msgRebuildingSearchIndex,
	}

	// RULE: The start date identifies the run, so a task without one names no run
	if result.StartDate == 0 {
		return model.DomainSearchIndex{}, derp.Internal(location, "startDate is required")
	}

	return result, nil
}
