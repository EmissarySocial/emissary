package queries

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// These tests cover SyncSharedIndexes through the connection handle the caller provides -- the
// contract that replaced the old dial-a-fresh-client-per-call signature, whose never-disconnected
// clients leaked topology goroutines and sockets on every configuration reload.  They skip when
// no database is reachable, so `go test ./...` still passes on a machine without one.

// syncTestConnection is the local MongoDB that these tests require
const syncTestConnection = "mongodb://localhost:27017/?directConnection=true"

// newSyncTestDatabase connects to a local MongoDB and returns a throwaway database that is
// dropped when the test ends.  The test is skipped when no database is reachable.
func newSyncTestDatabase(t *testing.T) *mongo.Database {

	t.Helper()

	mongotest.Require(t, syncTestConnection)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(syncTestConnection))
	require.NoError(t, err)

	// A per-test database name keeps parallel runs (and real data) well clear of this
	database := client.Database("emissary_synctest_" + primitive.NewObjectID().Hex())

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = database.Drop(ctx)
		_ = client.Disconnect(ctx)
	})

	return database
}

// indexNames returns the names of every index on a collection
func indexNames(t *testing.T, collection *mongo.Collection) []string {

	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cursor, err := collection.Indexes().List(ctx)
	require.NoError(t, err)

	result := make([]string, 0)

	var index bson.M
	for cursor.Next(ctx) {
		require.NoError(t, cursor.Decode(&index))
		result = append(result, index["name"].(string))
	}

	return result
}

// TestSyncSharedIndexes pins the base case: syncing through a caller-provided database handle
// creates the shared indexes.  No connect string, no second client, nothing to leak.
func TestSyncSharedIndexes(t *testing.T) {

	database := newSyncTestDatabase(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	SyncSharedIndexes(ctx, database)

	// Spot-check one declared index on each of two shared collections
	require.Contains(t, indexNames(t, database.Collection("Document")), "idx_Document_Context")
	require.Contains(t, indexNames(t, database.Collection("ErrorLog")), "idx_ErrorLog_CreateDate")
}

// TestSyncSharedIndexes_Idempotent pins the property that makes syncing on every connection
// change safe: running twice converges to the same index set, with no errors and no duplicates.
func TestSyncSharedIndexes_Idempotent(t *testing.T) {

	database := newSyncTestDatabase(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	SyncSharedIndexes(ctx, database)
	first := indexNames(t, database.Collection("Document"))

	SyncSharedIndexes(ctx, database)
	second := indexNames(t, database.Collection("Document"))

	require.ElementsMatch(t, first, second)
}

// TestSyncSharedIndexes_CanceledContext pins the deadline contract: the caller owns the context
// (the factory runs this under its reload lock with a 60s budget), and a canceled context must
// end the sync promptly -- reported, not hung, not panicking.
func TestSyncSharedIndexes_CanceledContext(t *testing.T) {

	database := newSyncTestDatabase(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already canceled: every index operation should fail fast

	finished := make(chan struct{})

	go func() {
		defer close(finished)
		SyncSharedIndexes(ctx, database)
	}()

	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("SyncSharedIndexes did not return promptly with a canceled context")
	}
}

// TestSyncDomainIndexes pins the domain half of the same contract: syncing through a
// caller-provided database handle creates the domain indexes, with no second client dialed.
func TestSyncDomainIndexes(t *testing.T) {

	database := newSyncTestDatabase(t)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	SyncDomainIndexes(ctx, database)

	// Spot-check a declared index on a domain collection
	require.Contains(t, indexNames(t, database.Collection("Stream")), "idx_Stream_Parent")

	// The signin lockout's counters are indexed both ways (BUG-005917)
	signinIndexes := indexNames(t, database.Collection("SigninAttempt"))
	require.Contains(t, signinIndexes, "idx_SigninAttempt_Key")
	require.Contains(t, signinIndexes, "idx_SigninAttempt_Key_Folded")
}

// TestSyncDomainIndexes_Idempotent pins convergence: running twice yields the same index set.
func TestSyncDomainIndexes_Idempotent(t *testing.T) {

	database := newSyncTestDatabase(t)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	SyncDomainIndexes(ctx, database)
	first := indexNames(t, database.Collection("Stream"))

	SyncDomainIndexes(ctx, database)
	second := indexNames(t, database.Collection("Stream"))

	require.ElementsMatch(t, first, second)
}

// toolsCollectionNames returns the sorted name of every collection in a database
func toolsCollectionNames(t *testing.T, database *mongo.Database) []string {

	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	names, err := database.ListCollectionNames(ctx, bson.M{})
	require.NoError(t, err)

	slices.Sort(names)
	return names
}

// TestSyncSharedIndexes_Collections pins every collection the shared sync builds indexes on
func TestSyncSharedIndexes_Collections(t *testing.T) {

	database := newSyncTestDatabase(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	SyncSharedIndexes(ctx, database)

	require.Equal(t, []string{"DigitalDome", "Document", "ErrorLog", "Host", "JWT", "LinkPreview", "Log", "Queue"}, toolsCollectionNames(t, database))

	// The link preview cache expires through its TTL index
	require.Equal(t, []string{"_id_", "idx_LinkPreview_Expires"}, indexNames(t, database.Collection("LinkPreview")))
}

// TestSyncSharedIndexes_KeepsData pins that syncing over existing records removes none of them
func TestSyncSharedIndexes_KeepsData(t *testing.T) {

	database := newSyncTestDatabase(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	_, err := database.Collection("LinkPreview").InsertOne(ctx, bson.M{"url": "https://example.com/1", "expiresAt": time.Now().Add(time.Hour)})
	require.NoError(t, err)

	SyncSharedIndexes(ctx, database)
	SyncSharedIndexes(ctx, database)

	count, err := database.Collection("LinkPreview").CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
}

// TestSyncSharedIndexes_CanceledContextBuildsNothing pins that every failed collection is skipped, not half built
func TestSyncSharedIndexes_CanceledContextBuildsNothing(t *testing.T) {

	database := newSyncTestDatabase(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	requireReturns(t, func() { SyncSharedIndexes(ctx, database) })

	require.Empty(t, toolsCollectionNames(t, database))
}

// TestSyncDomainIndexes_Collections pins every collection the domain sync builds indexes on
func TestSyncDomainIndexes_Collections(t *testing.T) {

	database := newSyncTestDatabase(t)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	SyncDomainIndexes(ctx, database)

	require.Equal(t, []string{
		"Annotation", "Attachment", "Bookmark", "Circle", "Collection", "CollectionItem", "Connection",
		"Conversation", "Domain", "EncryptionKey", "Folder", "Follower", "Following", "Group", "Identity",
		"Inbox", "JWT", "KeyPackage", "MerchantAccount", "NewsFeed", "Notification", "OAuthClient",
		"OAuthUserToken", "Outbox", "OutboxItem", "Privilege", "Product", "PushSubscription", "Relay",
		"Response", "Rule", "RuleSuppression", "SearchQuery", "SearchResult", "SearchTag", "SigninAttempt",
		"StarterPack", "Stream", "StreamDraft", "StreamSource", "TagFollow", "TagRelay", "User", "UserConnection",
	}, toolsCollectionNames(t, database))

	// The shared collections are not touched by a domain sync
	require.NotContains(t, toolsCollectionNames(t, database), "LinkPreview")
	require.NotContains(t, toolsCollectionNames(t, database), "Document")
}

// TestSyncDomainIndexes_PinnedIndexSets pins the full index list of the Bookmark, Stream, and User collections
func TestSyncDomainIndexes_PinnedIndexSets(t *testing.T) {

	database := newSyncTestDatabase(t)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	SyncDomainIndexes(ctx, database)

	require.ElementsMatch(t, []string{"_id_", "idx_Bookmark_Recycle", "idx_Bookmark_UserURL"}, indexNames(t, database.Collection("Bookmark")))

	require.ElementsMatch(t, []string{
		"_id_", "idx_Stream_Recycle", "idx_Stream_Parent", "idx_Stream_Token", "idx_Stream_PublishDate",
		"idx_Stream_InReplyTo", "idx_Stream_AttributedTo", "idx_Stream_OutboxByAuthor", "idx_Stream_OutboxByDate",
		"idx_Stream_Privileges",
	}, indexNames(t, database.Collection("Stream")))

	require.ElementsMatch(t, []string{
		"_id_", "idx_User_Recycle", "idx_User_Username", "idx_User_Username_Folded", "idx_User_Email",
		"idx_User_Profile", "idx_User_FollowerCount", "idx_User_Primary",
	}, indexNames(t, database.Collection("User")))
}

// TestSyncDomainIndexes_CanceledContext pins that a canceled sync reports every collection, returns, and builds nothing
func TestSyncDomainIndexes_CanceledContext(t *testing.T) {

	database := newSyncTestDatabase(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	requireReturns(t, func() { SyncDomainIndexes(ctx, database) })

	require.Empty(t, toolsCollectionNames(t, database))
}

// TestSyncDomainIndexes_OneBrokenCollectionDoesNotStopTheRest pins that a collection whose index cannot be built is skipped
func TestSyncDomainIndexes_OneBrokenCollectionDoesNotStopTheRest(t *testing.T) {

	database := newSyncTestDatabase(t)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Two live Users with one username make the unique username index impossible to build
	for range 2 {
		_, err := database.Collection("User").InsertOne(ctx, bson.M{"username": "alice", "profileUrl": primitive.NewObjectID().Hex(), "deleteDate": 0})
		require.NoError(t, err)
	}

	SyncDomainIndexes(ctx, database)

	userIndexes := indexNames(t, database.Collection("User"))
	require.NotContains(t, userIndexes, "idx_User_Username")
	require.Contains(t, userIndexes, "idx_User_Profile", "the User collection's other indexes are still built")
	require.Contains(t, indexNames(t, database.Collection("Stream")), "idx_Stream_Token", "later collections are still synced")
}
