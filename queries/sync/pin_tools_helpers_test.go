package sync

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// toolsIndex is one index as MongoDB reports it, with its key order preserved
type toolsIndex struct {
	Key                     bson.D `bson:"key"`
	Unique                  bool   `bson:"unique"`
	Sparse                  bool   `bson:"sparse"`
	ExpireAfterSeconds      *int32 `bson:"expireAfterSeconds"`
	PartialFilterExpression bson.M `bson:"partialFilterExpression"`
}

// toolsIndexes returns every index on a collection except the default one, by name
func toolsIndexes(t *testing.T, collection *mongo.Collection) map[string]toolsIndex {

	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cursor, err := collection.Indexes().List(ctx)
	require.NoError(t, err)

	result := make(map[string]toolsIndex)

	for cursor.Next(ctx) {

		var named struct {
			Name string `bson:"name"`
		}

		var index toolsIndex

		require.NoError(t, cursor.Decode(&named))
		require.NoError(t, cursor.Decode(&index))

		if named.Name != "_id_" {
			result[named.Name] = index
		}
	}

	require.NoError(t, cursor.Err())
	return result
}

// toolsLive is the partial filter of an index that holds only records that are not deleted
func toolsLive() bson.M {
	return bson.M{"deleteDate": int32(0)}
}

// toolsRecycleIndex is the index every recycled collection has on its deleted records
func toolsRecycleIndex() toolsIndex {
	return toolsIndex{
		Key:                     bson.D{{Key: "deleteDate", Value: int32(1)}},
		PartialFilterExpression: bson.M{"deleteDate": bson.M{"$gt": int32(0)}},
	}
}

// toolsCanceled returns a context that is already canceled
func toolsCanceled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// toolsRequireSyncIsStable runs a sync function twice more and confirms the indexes do not change
func toolsRequireSyncIsStable(t *testing.T, database *mongo.Database, collection string, sync func(context.Context, *mongo.Database) error) {

	t.Helper()

	before := toolsIndexes(t, database.Collection(collection))

	require.NoError(t, sync(context.Background(), database))
	require.NoError(t, sync(context.Background(), database))

	require.Equal(t, before, toolsIndexes(t, database.Collection(collection)))
}
