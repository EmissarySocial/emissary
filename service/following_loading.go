package service

import (
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Loading Followings
 *
 * A new Following is LOADING until its first poll ends, and each
 * Folder stores how many of its Followings are loading, so the
 * inbox can show it without a query.  Inside a transaction, the
 * recount waits for the commit.  Each load queues one
 * CheckFollowingLoad task for ten minutes after it began, which
 * restarts the load if it stalled, and recounts its Folder.
 ******************************************/

// TaskCheckFollowingLoad is the name of the task that checks one load once it has had time to finish
const TaskCheckFollowingLoad = "CheckFollowingLoad"

// TaskRecountFolderLoading is the name of the task that recounts one Folder's loading Followings
// after a transaction commits
const TaskRecountFolderLoading = "RecountFolderLoading"

// followingStallTimeout is how long a Following may be LOADING before its load is restarted
const followingStallTimeout = 10 * time.Minute

// followingStallLimit is the stall, counted in a row, at which a load is marked as failed instead
const followingStallLimit = 3

// followingStallMessage is the status message of a Following whose load stalled too often
const followingStallMessage = "Timed out loading posts"

// ConnectPushServiceSignature returns the queue signature of the task that connects ONE Following
func ConnectPushServiceSignature(followingID primitive.ObjectID) string {
	return "ConnectPushService:" + followingID.Hex()
}

// PollFollowingSignature returns the queue signature that collapses duplicate polls of ONE
// Following record
func PollFollowingSignature(followingID primitive.ObjectID) string {

	// RULE: This must key on the FollowingID and nothing coarser.  A signature built from the
	// UserID would make every Following of one User collapse into a single task, silently
	// leaving all but one of their follows unpolled.
	return "PollFollowing-Record:" + followingID.Hex()
}

// CheckFollowingLoadSignature returns the queue signature of the task that checks ONE Following's load
func CheckFollowingLoadSignature(followingID primitive.ObjectID) string {
	return TaskCheckFollowingLoad + ":" + followingID.Hex()
}

// RecountFolderLoadingSignature returns the queue signature that collapses the recounts of ONE Folder
func RecountFolderLoadingSignature(folderID primitive.ObjectID) string {
	return TaskRecountFolderLoading + ":" + folderID.Hex()
}

// CountLoading returns how many of a User's Followings in one Folder are loading their first posts
func (service *Following) CountLoading(session data.Session, userID primitive.ObjectID, folderID primitive.ObjectID) (int, error) {

	const location = "service.Following.CountLoading"

	criteria := exp.Equal("userId", userID).
		AndEqual("folderId", folderID).
		AndEqual("status", model.FollowingStatusLoading)

	count, err := service.Count(session, criteria)

	if err != nil {
		return 0, derp.Wrap(err, location, "Counting loading Followings", userID, folderID)
	}

	return int(count), nil
}

// saveStatus saves a Following whose status has been set, tells its User, and recounts its
// Folder when the Following started or stopped loading
func (service *Following) saveStatus(session data.Session, following *model.Following, wasLoading bool, note string) error {

	const location = "service.Following.saveStatus"

	// Save the Following to the database (no other business rules)
	if err := service.collection(session).Save(following, note); err != nil {
		return derp.Wrap(err, location, "Saving Following", following.FollowingID)
	}

	// Notify the user that their Following list has been changed
	service.sseUpdateChannel <- realtime.NewMessage_FollowingUpdated(following.UserID)

	// RULE: Only a Following that starts or stops loading changes its Folder's count
	if wasLoading || (following.Status == model.FollowingStatusLoading) {
		service.recountLoading(session, following.UserID, following.FolderID.Value())
	}

	return nil
}

// recountLoading stores the number of loading Followings in one Folder, at once outside a
// transaction, or after the transaction commits
func (service *Following) recountLoading(session data.Session, userID primitive.ObjectID, folderID primitive.ObjectID) {

	const location = "service.Following.recountLoading"

	// A Following with no Folder is counted nowhere
	if userID.IsZero() || folderID.IsZero() {
		return
	}

	// RULE: Never write the Folder inside a transaction.  A poll writes the unread count outside its
	// transaction, so a write inside it is a WriteConflict, and one outside it waits for a Folder
	// that the same transaction has written, as Folder.Delete does (see AGENTS.md).
	if postcommit.From(session.Context()) != nil {
		postcommit.Publish(session, service.queue, TaskRecountFolderLoading, mapof.Any{
			"hostname": service.hostname,
			"userId":   userID.Hex(),
			"folderId": folderID.Hex(),
		}, queue.WithSignature(RecountFolderLoadingSignature(folderID)))
		return
	}

	// A failure is reported and not returned, because the next recount of this Folder repairs
	// it, and returning it would undo the status write that came first
	if err := service.RecountLoading(session, userID, folderID); err != nil {
		derp.Report(derp.Wrap(err, location, "Recounting loading Followings", userID, folderID))
	}
}

// RecountLoading counts the loading Followings in one Folder, and stores the number on the Folder
func (service *Following) RecountLoading(session data.Session, userID primitive.ObjectID, folderID primitive.ObjectID) error {

	const location = "service.Following.RecountLoading"

	loadingCount, err := service.CountLoading(session, userID, folderID)

	if err != nil {
		return derp.Wrap(err, location, "Counting loading Followings", userID, folderID)
	}

	if err := queries.FolderSetLoadingCount(session, userID, folderID, loadingCount); err != nil {
		return derp.Wrap(err, location, "Storing loading count", userID, folderID)
	}

	// One loading Following!  Ah, ah, ah!
	return nil
}

// CheckLoad restarts the load of one Following that is still LOADING from the load that began
// at `loadStarted`, and recounts its Folder
func (service *Following) CheckLoad(session data.Session, userID primitive.ObjectID, followingID primitive.ObjectID, loadStarted int64) error {

	const location = "service.Following.CheckLoad"

	// Restart the load, or fail it, if it is still the one this check was queued for
	if err := service.restartStalled(session, userID, followingID, loadStarted); err != nil {
		return derp.Wrap(err, location, "Restarting stalled Following", followingID)
	}

	// Load the Following as it is now
	following := model.NewFollowing()

	if err := service.LoadByID(session, userID, followingID, &following); err != nil {

		// A deleted Following recounted its Folder when it was deleted
		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Loading Following", followingID)
	}

	// Recount the Folder, which also repairs a count that two servers wrote at once
	service.recountLoading(session, following.UserID, following.FolderID.Value())

	// Have you tried turning it off and on again?
	return nil
}

// restartStalled claims one stalled load, then fails the Following or starts its load again
func (service *Following) restartStalled(session data.Session, userID primitive.ObjectID, followingID primitive.ObjectID, loadStarted int64) error {

	const location = "service.Following.restartStalled"

	// RULE: Only the server whose claim matched restarts the load.  The claim counts the stall.
	claimed, err := queries.ClaimStalledFollowing(session, followingID, loadStarted, time.Now().Unix())

	if err != nil {
		return derp.Wrap(err, location, "Claiming stalled Following", followingID)
	}

	if !claimed {
		return nil
	}

	// Load the Following as the claim left it
	following := model.NewFollowing()

	if err := service.LoadByID(session, userID, followingID, &following); err != nil {
		return derp.Wrap(err, location, "Loading stalled Following", followingID)
	}

	// RULE: A load that stalls followingStallLimit times in a row fails, and the poll retries it on its backoff
	if following.ErrorCount >= followingStallLimit {

		service.cancelLoad(followingID)

		if err := service.SetStatusFailure(session, &following, followingStallMessage); err != nil {
			return derp.Wrap(err, location, "Failing stalled Following", followingID)
		}

		return nil
	}

	// Start the load again, the same way a new follow starts it, with a check of its own
	service.queueLoad(session, &following)
	return nil
}

// queueLoad queues the task that loads a Following's first posts, and the task that checks the
// load ten minutes after it began
func (service *Following) queueLoad(session data.Session, following *model.Following) {

	// RULE: Cancel any earlier load first, or the new tasks' signatures would be refused as duplicates
	service.cancelLoad(following.FollowingID)

	// Connect to the Following's push service, which then queues the first poll
	postcommit.Publish(session, service.queue, "ConnectPushService", mapof.Any{
		"hostname":    service.hostname,
		"userId":      following.UserID.Hex(),
		"followingId": following.FollowingID.Hex(),
	}, queue.WithSignature(ConnectPushServiceSignature(following.FollowingID)))

	// The start time names this load, so a check left over from an earlier load restarts nothing
	loadStarted := following.LastPolled

	postcommit.Publish(session, service.queue, TaskCheckFollowingLoad, mapof.Any{
		"hostname":    service.hostname,
		"userId":      following.UserID.Hex(),
		"followingId": following.FollowingID.Hex(),
		"loadStarted": loadStarted,
	},
		queue.WithStartTime(time.Unix(loadStarted, 0).Add(followingStallTimeout)),
		queue.WithSignature(CheckFollowingLoadSignature(following.FollowingID)))
}

// cancelLoad removes the queued tasks of a Following's load
func (service *Following) cancelLoad(followingID primitive.ObjectID) {

	const location = "service.Following.cancelLoad"

	// A failure is reported and not returned, because a task left behind only repeats work.
	// A running task keeps its row until it ends, so this also removes the check that called
	// it, which is what lets restartStalled queue the next check under the same signature.

	// RULE: A service built without a queue has no tasks to cancel, and a nil queue panics
	if service.queue == nil {
		return
	}

	signatures := []string{
		ConnectPushServiceSignature(followingID),
		PollFollowingSignature(followingID),
		CheckFollowingLoadSignature(followingID),
	}

	for _, signature := range signatures {
		if err := service.queue.Delete(signature); err != nil {
			derp.Report(derp.Wrap(err, location, "Deleting queued task", signature))
		}
	}
}
