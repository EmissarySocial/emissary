package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/turbine/queue_mongo"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// loadingFixture is a Following service over a throwaway replica-set database, with a queue
// that stores its tasks there and never runs them
type loadingFixture struct {
	database *mongo.Database
	server   data.Server
	session  data.Session
	service  *Following
	queue    *queue.Queue
}

// newLoadingFixture returns a loadingFixture, or skips the test when no replica set is reachable
func newLoadingFixture(t *testing.T) loadingFixture {

	t.Helper()

	database := newDomainTestDatabase(t)
	server := mongodb.NewServer(database)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	session, err := server.Session(ctx)
	require.NoError(t, err)

	q := queue.New(queue.WithStorage(queue_mongo.New(database, 16, 1)))

	service := &Following{
		folderService:    &Folder{},
		hostname:         "example.com",
		queue:            q,
		sseUpdateChannel: make(chan realtime.Message, 256),
	}

	return loadingFixture{database: database, server: server, session: session, service: service, queue: q}
}

// saveFollowing stores a Following in the given Folder, with the given status, poll time, and error count
func (fixture loadingFixture) saveFollowing(t *testing.T, userID primitive.ObjectID, folderID primitive.ObjectID, status string, lastPolled int64, errorCount int) model.Following {

	t.Helper()

	following := model.NewFollowing()
	following.UserID = userID
	following.FolderID.Set(folderID)
	following.Status = status
	following.LastPolled = lastPolled
	following.ErrorCount = errorCount
	require.NoError(t, fixture.service.collection(fixture.session).Save(&following, "test"))

	return following
}

// saveFolder stores a Folder that shows the given loading count
func (fixture loadingFixture) saveFolder(t *testing.T, userID primitive.ObjectID, loadingCount int) model.Folder {

	t.Helper()

	folder := model.NewFolder()
	folder.UserID = userID
	folder.LoadingCount = loadingCount
	require.NoError(t, fixture.session.Collection("Folder").Save(&folder, "test"))

	return folder
}

// loadingCount returns the loading count a Folder has stored
func (fixture loadingFixture) loadingCount(t *testing.T, folderID primitive.ObjectID) int {

	t.Helper()

	var folder struct {
		LoadingCount int `bson:"loadingCount"`
	}

	require.NoError(t, fixture.database.Collection("Folder").FindOne(context.Background(), bson.M{"_id": folderID}).Decode(&folder))
	return folder.LoadingCount
}

// load returns a Following as it is stored
func (fixture loadingFixture) load(t *testing.T, following model.Following) model.Following {

	t.Helper()

	result := model.NewFollowing()
	require.NoError(t, fixture.service.LoadByID(fixture.session, following.UserID, following.FollowingID, &result))
	return result
}

// tasks returns the stored tasks that carry a signature
func (fixture loadingFixture) tasks(t *testing.T, signature string) []bson.M {

	t.Helper()

	cursor, err := fixture.database.Collection(queue_mongo.CollectionQueue).Find(context.Background(), bson.M{"signature": signature})
	require.NoError(t, err)

	result := make([]bson.M, 0)
	require.NoError(t, cursor.All(context.Background(), &result))
	return result
}

// TestFollowing_CountLoading confirms that only one User's LOADING Followings in one Folder are counted
func TestFollowing_CountLoading(t *testing.T) {

	fixture := newLoadingFixture(t)

	userID := primitive.NewObjectID()
	feeds := primitive.NewObjectID()
	videos := primitive.NewObjectID()
	now := time.Now().Unix()

	fixture.saveFollowing(t, userID, feeds, model.FollowingStatusLoading, now, 0)
	fixture.saveFollowing(t, userID, feeds, model.FollowingStatusLoading, now, 0)
	fixture.saveFollowing(t, userID, feeds, model.FollowingStatusSuccess, now, 0)                  // loaded
	fixture.saveFollowing(t, userID, videos, model.FollowingStatusLoading, now, 0)                 // another Folder
	fixture.saveFollowing(t, primitive.NewObjectID(), feeds, model.FollowingStatusLoading, now, 0) // someone else's

	count, err := fixture.service.CountLoading(fixture.session, userID, feeds)
	require.NoError(t, err)
	require.Equal(t, 2, count)
}

// TestFollowing_SaveStatus_Recounts confirms the Folder's count moves as a Following starts and finishes loading
func TestFollowing_SaveStatus_Recounts(t *testing.T) {

	fixture := newLoadingFixture(t)
	userID := primitive.NewObjectID()
	folder := fixture.saveFolder(t, userID, 0)
	following := fixture.saveFollowing(t, userID, folder.FolderID, model.FollowingStatusNew, 0, 0)

	require.NoError(t, fixture.service.SetStatusLoading(fixture.session, &following))
	require.Equal(t, 1, fixture.loadingCount(t, folder.FolderID))

	require.NoError(t, fixture.service.SetStatusPolling(fixture.session, &following))
	require.Equal(t, 1, fixture.loadingCount(t, folder.FolderID), "a Following set up for polling is still loading")

	require.NoError(t, fixture.service.SetStatusPollSuccessAfter(fixture.session, &following, time.Hour))
	require.Equal(t, 0, fixture.loadingCount(t, folder.FolderID))
}

// TestFollowing_SaveStatus_InTransaction confirms a status write inside a transaction leaves its
// Folder to a recount after the commit, so it neither conflicts with the unread count, which is
// written outside the transaction, nor waits for a Folder the transaction has written
func TestFollowing_SaveStatus_InTransaction(t *testing.T) {

	fixture := newLoadingFixture(t)
	userID := primitive.NewObjectID()

	// endLoad runs a poll's last steps in a transaction, after the given write
	endLoad := func(t *testing.T, before func(session data.Session, folder *model.Folder) error) (model.Folder, error) {

		folder := fixture.saveFolder(t, userID, 1)
		following := fixture.saveFollowing(t, userID, folder.FolderID, model.FollowingStatusLoading, time.Now().Unix(), 0)

		// A conflict aborts the transaction, and the driver retries it for two minutes
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := postcommit.WithTransaction(ctx, fixture.server, fixture.queue, func(session data.Session) (any, error) {

			// The transaction's first read fixes its snapshot, as the poll's first save does
			if _, err := fixture.service.CountLoading(session, userID, folder.FolderID); err != nil {
				return nil, err
			}

			if err := before(session, &folder); err != nil {
				return nil, err
			}

			if err := fixture.service.SetStatusPollSuccessAfter(session, &following, time.Hour); err != nil {
				return nil, err
			}

			return nil, nil
		})

		return folder, err
	}

	// recountsAfterCommit confirms the recount waited for the commit, then runs it as the task would
	recountsAfterCommit := func(t *testing.T, folder model.Folder) {
		require.Len(t, fixture.tasks(t, RecountFolderLoadingSignature(folder.FolderID)), 1)
		require.Equal(t, 1, fixture.loadingCount(t, folder.FolderID), "nothing writes the count inside the transaction")

		require.NoError(t, fixture.service.RecountLoading(fixture.session, userID, folder.FolderID))
		require.Equal(t, 0, fixture.loadingCount(t, folder.FolderID))
	}

	t.Run("after the unread count is written outside the transaction", func(t *testing.T) {

		folder, err := endLoad(t, func(session data.Session, folder *model.Folder) error {
			return queries.FolderSetUnreadCount(session.Context(), session.Collection("Folder"), userID, folder.FolderID, 5)
		})

		require.NoError(t, err)
		recountsAfterCommit(t, folder)
	})

	t.Run("after the Folder is written inside the transaction", func(t *testing.T) {

		started := time.Now()

		folder, err := endLoad(t, func(session data.Session, folder *model.Folder) error {
			folder.Label = "Renamed"
			return session.Collection("Folder").Save(folder, "test")
		})

		require.NoError(t, err)
		require.Less(t, time.Since(started), 5*time.Second, "the recount must not wait for this transaction")
		recountsAfterCommit(t, folder)
	})

	t.Run("a rollback recounts nothing", func(t *testing.T) {

		rolledBack := fixture.saveFolder(t, userID, 1)
		following := fixture.saveFollowing(t, userID, rolledBack.FolderID, model.FollowingStatusLoading, time.Now().Unix(), 0)

		_, err := postcommit.WithTransaction(context.Background(), fixture.server, fixture.queue, func(session data.Session) (any, error) {
			if err := fixture.service.SetStatusPollSuccessAfter(session, &following, time.Hour); err != nil {
				return nil, err
			}
			return nil, derp.Internal("test", "Rolling back")
		})

		require.Error(t, err)
		require.Empty(t, fixture.tasks(t, RecountFolderLoadingSignature(rolledBack.FolderID)))
		require.Equal(t, model.FollowingStatusLoading, fixture.load(t, following).Status)
	})
}

// TestFollowing_SetStatusLoading_ResetsErrorCount confirms that failures before a load are not counted as its stalls
func TestFollowing_SetStatusLoading_ResetsErrorCount(t *testing.T) {

	fixture := newLoadingFixture(t)
	userID := primitive.NewObjectID()
	folder := fixture.saveFolder(t, userID, 0)

	// Two failed connects, then one that reaches the actor
	following := fixture.saveFollowing(t, userID, folder.FolderID, model.FollowingStatusFailure, 0, followingStallLimit-1)
	require.NoError(t, fixture.service.SetStatusLoading(fixture.session, &following))

	stored := fixture.load(t, following)
	require.Equal(t, 0, stored.ErrorCount)

	// So the first stall restarts the load, and does not fail it
	require.NoError(t, fixture.service.CheckLoad(fixture.session, userID, following.FollowingID, stored.LastPolled))

	stored = fixture.load(t, following)
	require.Equal(t, model.FollowingStatusLoading, stored.Status)
	require.Equal(t, 1, stored.ErrorCount)
}

// TestClaimStalledFollowing_TwoServersClaimOnce confirms that only one of several servers restarts a stalled load
func TestClaimStalledFollowing_TwoServersClaimOnce(t *testing.T) {

	fixture := newLoadingFixture(t)
	now := time.Now()
	loadStarted := now.Add(-followingStallTimeout).Unix()
	following := fixture.saveFollowing(t, primitive.NewObjectID(), primitive.NewObjectID(), model.FollowingStatusLoading, loadStarted, 0)

	const servers = 8
	var wins sync.WaitGroup
	results := make(chan bool, servers)

	for range servers {
		wins.Add(1)
		go func() {
			defer wins.Done()

			session, err := fixture.server.Session(context.Background())
			if err != nil {
				results <- false
				return
			}
			defer session.Close()

			claimed, err := queries.ClaimStalledFollowing(session, following.FollowingID, loadStarted, now.Unix())
			results <- (err == nil) && claimed
		}()
	}

	wins.Wait()
	close(results)

	claims := 0
	for claimed := range results {
		if claimed {
			claims++
		}
	}

	require.Equal(t, 1, claims)

	stored := fixture.load(t, following)
	require.Equal(t, 1, stored.ErrorCount, "the claim counts one stall")
	require.Equal(t, now.Unix(), stored.LastPolled)
}

// TestFollowing_QueueLoad confirms a load replaces any earlier one, and is checked ten minutes after it began
func TestFollowing_QueueLoad(t *testing.T) {

	fixture := newLoadingFixture(t)
	loadStarted := time.Now().Unix()
	following := fixture.saveFollowing(t, primitive.NewObjectID(), primitive.NewObjectID(), model.FollowingStatusLoading, loadStarted, 0)

	// An earlier load's tasks are still queued
	earlier := fixture.queueEarlierLoad(t, following)

	fixture.service.queueLoad(fixture.session, &following)

	connect := fixture.tasks(t, ConnectPushServiceSignature(following.FollowingID))
	require.Len(t, connect, 1)
	require.NotEqual(t, earlier[0]["_id"], connect[0]["_id"], "the earlier connect task is replaced")
	require.Empty(t, fixture.tasks(t, PollFollowingSignature(following.FollowingID)), "the earlier poll is cancelled")

	check := fixture.tasks(t, CheckFollowingLoadSignature(following.FollowingID))
	require.Len(t, check, 1)
	require.NotEqual(t, earlier[1]["_id"], check[0]["_id"], "the earlier check is replaced")
	require.Equal(t, TaskCheckFollowingLoad, check[0]["name"])
	require.Equal(t, loadStarted+int64(followingStallTimeout/time.Second), check[0]["startDate"])
	require.Equal(t, loadStarted, taskArgument(t, check[0], "loadStarted"))
}

// TestFollowing_CheckLoad confirms a stalled load is cancelled and restarted with a new check, a
// load that keeps stalling fails, a newer or finished load is left alone, and the Folder is recounted
func TestFollowing_CheckLoad(t *testing.T) {

	fixture := newLoadingFixture(t)
	userID := primitive.NewObjectID()
	loadStarted := time.Now().Add(-followingStallTimeout).Unix()

	t.Run("a stalled load is cancelled and started again", func(t *testing.T) {

		folder := fixture.saveFolder(t, userID, 0)
		stalled := fixture.saveFollowing(t, userID, folder.FolderID, model.FollowingStatusLoading, loadStarted, 0)
		earlier := fixture.queueEarlierLoad(t, stalled)

		require.NoError(t, fixture.service.CheckLoad(fixture.session, userID, stalled.FollowingID, loadStarted))

		stored := fixture.load(t, stalled)
		require.Equal(t, model.FollowingStatusLoading, stored.Status)
		require.Equal(t, 1, stored.ErrorCount)
		require.Greater(t, stored.LastPolled, loadStarted, "the restart begins a new load")

		connect := fixture.tasks(t, ConnectPushServiceSignature(stalled.FollowingID))
		require.Len(t, connect, 1)
		require.NotEqual(t, earlier[0]["_id"], connect[0]["_id"], "the old connect task is replaced")
		require.Empty(t, fixture.tasks(t, PollFollowingSignature(stalled.FollowingID)), "the old poll is cancelled")

		check := fixture.tasks(t, CheckFollowingLoadSignature(stalled.FollowingID))
		require.Len(t, check, 1, "the running check is replaced by the next one")
		require.Equal(t, stored.LastPolled, taskArgument(t, check[0], "loadStarted"))

		require.Equal(t, 1, fixture.loadingCount(t, folder.FolderID), "the restarted load still counts")
	})

	t.Run("the stall that reaches the limit fails", func(t *testing.T) {

		folder := fixture.saveFolder(t, userID, 1)
		failing := fixture.saveFollowing(t, userID, folder.FolderID, model.FollowingStatusLoading, loadStarted, followingStallLimit-1)
		fixture.queueEarlierLoad(t, failing)

		require.NoError(t, fixture.service.CheckLoad(fixture.session, userID, failing.FollowingID, loadStarted))

		stored := fixture.load(t, failing)
		require.Equal(t, model.FollowingStatusFailure, stored.Status)
		require.Equal(t, followingStallMessage, stored.StatusMessage)
		require.Empty(t, fixture.tasks(t, ConnectPushServiceSignature(failing.FollowingID)), "a failed load is not restarted")
		require.Empty(t, fixture.tasks(t, CheckFollowingLoadSignature(failing.FollowingID)), "a failed load is not checked again")
		require.Equal(t, 0, fixture.loadingCount(t, folder.FolderID))
	})

	t.Run("a newer load is left to its own check", func(t *testing.T) {

		newer := time.Now().Unix()
		folder := fixture.saveFolder(t, userID, 0)
		following := fixture.saveFollowing(t, userID, folder.FolderID, model.FollowingStatusLoading, newer, 0)

		require.NoError(t, fixture.service.CheckLoad(fixture.session, userID, following.FollowingID, loadStarted))

		stored := fixture.load(t, following)
		require.Equal(t, 0, stored.ErrorCount)
		require.Equal(t, newer, stored.LastPolled)
		require.Empty(t, fixture.tasks(t, ConnectPushServiceSignature(following.FollowingID)))
		require.Equal(t, 1, fixture.loadingCount(t, folder.FolderID), "the Folder is still recounted")
	})

	t.Run("a finished load repairs its Folder's count", func(t *testing.T) {

		folder := fixture.saveFolder(t, userID, 3)
		finished := fixture.saveFollowing(t, userID, folder.FolderID, model.FollowingStatusSuccess, loadStarted, 0)

		require.NoError(t, fixture.service.CheckLoad(fixture.session, userID, finished.FollowingID, loadStarted))

		require.Equal(t, model.FollowingStatusSuccess, fixture.load(t, finished).Status)
		require.Empty(t, fixture.tasks(t, ConnectPushServiceSignature(finished.FollowingID)))
		require.Equal(t, 0, fixture.loadingCount(t, folder.FolderID))
	})

	t.Run("a deleted Following ends the check", func(t *testing.T) {
		require.NoError(t, fixture.service.CheckLoad(fixture.session, userID, primitive.NewObjectID(), loadStarted))
	})

	t.Run("a second run of one check restarts nothing", func(t *testing.T) {

		folder := fixture.saveFolder(t, userID, 0)
		stalled := fixture.saveFollowing(t, userID, folder.FolderID, model.FollowingStatusLoading, loadStarted, 0)

		require.NoError(t, fixture.service.CheckLoad(fixture.session, userID, stalled.FollowingID, loadStarted))
		require.NoError(t, fixture.service.CheckLoad(fixture.session, userID, stalled.FollowingID, loadStarted))
		require.Equal(t, 1, fixture.load(t, stalled).ErrorCount)
	})
}

// queueEarlierLoad stores the connect, poll, and check tasks of an earlier load, and returns the
// connect and check tasks in that order
func (fixture loadingFixture) queueEarlierLoad(t *testing.T, following model.Following) []bson.M {

	t.Helper()

	args := mapof.Any{"hostname": "example.com", "userId": following.UserID.Hex(), "followingId": following.FollowingID.Hex()}
	require.NoError(t, fixture.queue.Publish(queue.NewTask("ConnectPushService", args, queue.WithSignature(ConnectPushServiceSignature(following.FollowingID)))))
	require.NoError(t, fixture.queue.Publish(queue.NewTask("PollFollowing-Record", args, queue.WithSignature(PollFollowingSignature(following.FollowingID)))))
	require.NoError(t, fixture.queue.Publish(queue.NewTask(TaskCheckFollowingLoad, args, queue.WithSignature(CheckFollowingLoadSignature(following.FollowingID)))))

	connect := fixture.tasks(t, ConnectPushServiceSignature(following.FollowingID))
	check := fixture.tasks(t, CheckFollowingLoadSignature(following.FollowingID))
	require.Len(t, connect, 1)
	require.Len(t, check, 1)

	return []bson.M{connect[0], check[0]}
}

// taskArgument returns one argument of a stored task
func taskArgument(t *testing.T, task bson.M, name string) any {

	t.Helper()

	arguments, isMap := task["arguments"].(bson.M)
	require.True(t, isMap, "a stored task's arguments are a document")

	return arguments[name]
}
