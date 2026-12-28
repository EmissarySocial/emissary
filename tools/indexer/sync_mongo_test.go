package indexer

import (
	"context"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// syncTestConnection is the local MongoDB that these tests require
const syncTestConnection = "mongodb://localhost:27017/?directConnection=true"

// TestSync_KeepsCollatedIndex confirms that what MongoDB reports for a collated index matches its model,
// and that a second Sync keeps the index rather than dropping and rebuilding it
func TestSync_KeepsCollatedIndex(t *testing.T) {

	collection := newSyncTestCollection(t)
	ctx := context.Background()

	// Sync removes the indexes it keeps from the set it is given, so each call gets its own
	declared := func() IndexSet {
		return IndexSet{"idx_Example_Folded": foldedIndex()}
	}

	require.NoError(t, Sync(ctx, collection, declared()))
	require.True(t, compareModel(listedIndex(t, collection, "idx_Example_Folded"), foldedIndex()))

	// Use the index once, so that a rebuild would show as a counter reset to zero
	_, err := collection.InsertOne(ctx, bson.M{"username": "alice"})
	require.NoError(t, err)

	findOptions := options.FindOne().
		SetHint("idx_Example_Folded").
		SetCollation(&options.Collation{Locale: "en", Strength: 2})

	require.NoError(t, collection.FindOne(ctx, bson.M{"username": "ALICE"}, findOptions).Err())
	require.Equal(t, int64(1), indexOps(t, collection, "idx_Example_Folded"))

	require.NoError(t, Sync(ctx, collection, declared()))
	require.Equal(t, int64(1), indexOps(t, collection, "idx_Example_Folded"), "a second Sync must keep the index, not rebuild it")
}

// newSyncTestCollection returns a collection in a throwaway database on the local MongoDB, dropped when
// the test ends. The test is skipped in -short mode, or when no server is reachable.
func newSyncTestCollection(t *testing.T) *mongo.Collection {

	t.Helper()

	mongotest.Require(t, syncTestConnection)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(syncTestConnection))
	require.NoError(t, err)

	database := client.Database("emissary_indexertest_" + primitive.NewObjectID().Hex())

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = database.Drop(ctx)     // A leftover test database is harmless
		_ = client.Disconnect(ctx) // ...and so is a connection closed by process exit
	})

	return database.Collection("Example")
}

// listedIndex returns the named index as listIndexes reports it, in the shape that Sync reads
func listedIndex(t *testing.T, collection *mongo.Collection, name string) mapof.Any {

	t.Helper()

	cursor, err := collection.Indexes().List(context.Background())
	require.NoError(t, err)

	for index := range rangeFunc[mapof.Any](context.Background(), cursor) {
		if index.GetString("name") == name {
			return index
		}
	}

	require.FailNow(t, "index not found", name)
	return nil
}

// indexOps returns the number of operations that have used the named index since it was built
func indexOps(t *testing.T, collection *mongo.Collection, name string) int64 {

	t.Helper()

	pipeline := mongo.Pipeline{
		{{Key: "$indexStats", Value: bson.M{}}},
		{{Key: "$match", Value: bson.M{"name": name}}},
	}

	cursor, err := collection.Aggregate(context.Background(), pipeline)
	require.NoError(t, err)

	var stats []struct {
		Accesses struct {
			Ops int64 `bson:"ops"`
		} `bson:"accesses"`
	}

	require.NoError(t, cursor.All(context.Background(), &stats))
	require.Len(t, stats, 1, "index %s", name)

	return stats[0].Accesses.Ops
}

// TestSync_KeepsOldIndexWhenRebuildFails confirms that a changed index that cannot be built leaves
// the old index in place
func TestSync_KeepsOldIndexWhenRebuildFails(t *testing.T) {

	collection := newSyncTestCollection(t)
	ctx := context.Background()

	// Step 1: Index "email" without a unique rule, then store the same email twice
	plain := mongo.IndexModel{Keys: bson.D{{Key: "email", Value: 1}}}
	require.NoError(t, Sync(ctx, collection, IndexSet{"idx_Example_Email": plain}))

	_, err := collection.InsertMany(ctx, []any{bson.M{"email": "a@example.com"}, bson.M{"email": "a@example.com"}})
	require.NoError(t, err)

	// Step 2: Declare the index unique, which the duplicates make impossible to build
	unique := mongo.IndexModel{Keys: bson.D{{Key: "email", Value: 1}}, Options: options.Index().SetUnique(true)}
	require.NoError(t, Sync(ctx, collection, IndexSet{"idx_Example_Email": unique}), "a failed rebuild is reported, not returned")

	// Step 3: The old index is still there, as it was
	listed := listedIndex(t, collection, "idx_Example_Email")
	require.Equal(t, mapof.Any{"email": int32(1)}, listed.GetMap("key"), "the old index is restored: %v", listed)
	require.False(t, listed.GetBool("unique"), "the old index is restored without the new rule: %v", listed)

	// Step 4: Once the duplicate is gone, the next Sync builds the unique index
	_, err = collection.DeleteOne(ctx, bson.M{"email": "a@example.com"})
	require.NoError(t, err)

	require.NoError(t, Sync(ctx, collection, IndexSet{"idx_Example_Email": unique}))
	require.True(t, listedIndex(t, collection, "idx_Example_Email").GetBool("unique"), "the unique index is built")
}
