package service

import (
	"context"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/data"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// newIndexTestService returns a SearchResult service on the local replica set, and a session whose
// post-commit spool collects every task the service publishes
func newIndexTestService(t *testing.T) (*SearchResult, data.Session, *postcommit.Tasks) {

	t.Helper()

	server, _ := newReplicaSetSession(t)

	tasks := postcommit.NewTasks()
	session, err := server.Session(postcommit.WithContext(context.Background(), tasks))
	require.NoError(t, err)
	t.Cleanup(session.Close)

	searchTagService := NewSearchTag()
	service := NewSearchResult()
	service.hostname = "site.social"
	service.searchTagService = &searchTagService

	return &service, session, tasks
}

// newIndexTestResult returns a local SearchResult for the provided object, as the indexer builds it
func newIndexTestResult(objectID primitive.ObjectID, url string) model.SearchResult {
	result := model.NewSearchResult()
	result.Type = "Note"
	result.URL = url
	result.Name = "A Post"
	result.Tags = []string{"Gardening", "#soil"}
	result.Local = true
	result.SourceDomain = "site.social"
	result.ObjectID = objectID
	result.OwnerID = objectID
	return result
}

// countAnnouncements returns the number of SendSearchResult tasks waiting in the spool, and empties it
func countAnnouncements(tasks *postcommit.Tasks) int {

	result := 0

	for _, task := range tasks.Drain() {
		if task.Name == "SendSearchResult" {
			result++
		}
	}

	return result
}

// TestSearchResult_Sync_AnnouncesOnlyChanges confirms that every Sync stamps IndexDate, that only
// a new or changed record is announced, and that a renamed object keeps its one record
func TestSearchResult_Sync_AnnouncesOnlyChanges(t *testing.T) {

	service, session, tasks := newIndexTestService(t)
	objectID := primitive.NewObjectID()

	// A new record is stored and announced
	require.NoError(t, service.Sync(session, newIndexTestResult(objectID, "https://site.social/post")))
	require.Equal(t, 1, countAnnouncements(tasks))

	stored := model.NewSearchResult()
	require.NoError(t, service.Load(session, exp.Equal("objectId", objectID), &stored))
	require.NotZero(t, stored.IndexDate)

	// An unchanged record is stamped again, and not announced
	stored.IndexDate = 1
	require.NoError(t, service.collection(session).Save(&stored, "backdate"))

	require.NoError(t, service.Sync(session, newIndexTestResult(objectID, "https://site.social/post")))
	require.Equal(t, 0, countAnnouncements(tasks), "a fresh Shuffle value or a tag's spelling is not a change")

	require.NoError(t, service.Load(session, exp.Equal("objectId", objectID), &stored))
	require.Greater(t, stored.IndexDate, int64(1), "the sweep must see that this object still exists")

	// A changed URL updates the same record, and is announced
	require.NoError(t, service.Sync(session, newIndexTestResult(objectID, "https://site.social/renamed")))
	require.Equal(t, 1, countAnnouncements(tasks))

	count, err := service.Count(session, exp.Equal("objectId", objectID))
	require.NoError(t, err)
	require.Equal(t, int64(1), count, "the object keeps one record")
}

// TestSearchResult_Sync_AdoptsALegacyRecord confirms that a record stored before ObjectIDs is
// found by its URL and learns its object, instead of gaining a duplicate
func TestSearchResult_Sync_AdoptsALegacyRecord(t *testing.T) {

	service, session, _ := newIndexTestService(t)
	objectID := primitive.NewObjectID()

	legacy := newIndexTestResult(primitive.NilObjectID, "https://site.social/post")
	legacy.OwnerID = primitive.NilObjectID
	legacy.SourceDomain = ""
	require.NoError(t, service.collection(session).Save(&legacy, "legacy"))

	require.NoError(t, service.Sync(session, newIndexTestResult(objectID, "https://site.social/post")))

	stored := model.NewSearchResult()
	require.NoError(t, service.LoadByURL(session, "https://site.social/post", &stored))
	require.Equal(t, legacy.SearchResultID, stored.SearchResultID)
	require.Equal(t, objectID, stored.ObjectID)
	require.Equal(t, "site.social", stored.SourceDomain)
}

// TestSearchResult_Sync_RemovesByObject confirms that a removal marker deletes the object's record,
// whether it is found by ObjectID or only by URL
func TestSearchResult_Sync_RemovesByObject(t *testing.T) {

	service, session, _ := newIndexTestService(t)
	objectID := primitive.NewObjectID()

	require.NoError(t, service.Sync(session, newIndexTestResult(objectID, "https://site.social/post")))

	removal := newIndexTestResult(objectID, "https://site.social/moved")
	removal.DeleteDate = time.Now().Unix()
	require.NoError(t, service.Sync(session, removal))

	count, err := service.Count(session, exp.All())
	require.NoError(t, err)
	require.Zero(t, count)
}

// TestSearchResult_DeleteStale confirms which records the rebuild's sweep removes
func TestSearchResult_DeleteStale(t *testing.T) {

	service, session, _ := newIndexTestService(t)

	store := func(local bool, sourceDomain string, indexDate int64) primitive.ObjectID {
		result := newIndexTestResult(primitive.NewObjectID(), "https://"+sourceDomain+"/"+primitive.NewObjectID().Hex())
		result.Local = local
		result.SourceDomain = sourceDomain
		result.IndexDate = indexDate
		require.NoError(t, service.collection(session).Save(&result, "test"))
		return result.SearchResultID
	}

	fresh := store(true, "site.social", 2000)
	stale := store(true, "site.social", 500)
	oldHostname := store(true, "old.social", 2000)
	remote := store(false, "remote.social", 10)

	removed, err := service.DeleteStale(session, 1000)
	require.NoError(t, err)
	require.Equal(t, int64(2), removed)

	exists := func(searchResultID primitive.ObjectID) bool {
		result := model.NewSearchResult()
		return service.LoadByID(session, searchResultID, &result) == nil
	}

	require.True(t, exists(fresh), "a record written during the rebuild stays")
	require.False(t, exists(stale), "a record the rebuild did not write is removed")
	require.False(t, exists(oldHostname), "a local record under another hostname is removed")
	require.True(t, exists(remote), "a remote record is never swept")
}

// TestSearchResult_DeleteStale_NeedsAHostname confirms that the sweep refuses to run without
// a hostname, which would make every local record look foreign
func TestSearchResult_DeleteStale_NeedsAHostname(t *testing.T) {

	service, session := newResultService(&resultStore{})
	removed, err := service.DeleteStale(session, 1000)
	require.Error(t, err)
	require.Zero(t, removed)
}
