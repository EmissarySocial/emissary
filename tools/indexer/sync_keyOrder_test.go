package indexer

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// TestSameKeyOrder tells compound indexes apart by the order of their keys
func TestSameKeyOrder(t *testing.T) {

	live, err := bson.Marshal(bson.D{{Key: "key", Value: bson.D{{Key: "userId", Value: 1}, {Key: "createDate", Value: -1}}}})
	require.NoError(t, err)

	require.True(t, sameKeyOrder(live, mongo.IndexModel{Keys: bson.D{{Key: "userId", Value: 1}, {Key: "createDate", Value: -1}}}))
	require.False(t, sameKeyOrder(live, mongo.IndexModel{Keys: bson.D{{Key: "createDate", Value: -1}, {Key: "userId", Value: 1}}}))
	require.False(t, sameKeyOrder(live, mongo.IndexModel{Keys: bson.D{{Key: "userId", Value: 1}}}))
	require.True(t, sameKeyOrder(live, mongo.IndexModel{Keys: bson.M{"createDate": -1, "userId": 1}}), "an unordered declaration cannot disagree")
}

// TestSync_RebuildsIndexWhenKeyOrderChanges rebuilds a compound index whose declared key order changed
func TestSync_RebuildsIndexWhenKeyOrderChanges(t *testing.T) {

	collection := newSyncTestCollection(t)
	ctx := context.Background()

	declare := func(keys bson.D) IndexSet {
		return IndexSet{"idx_Example_Compound": mongo.IndexModel{Keys: keys}}
	}

	require.NoError(t, Sync(ctx, collection, declare(bson.D{{Key: "userId", Value: 1}, {Key: "createDate", Value: -1}})))
	require.NoError(t, Sync(ctx, collection, declare(bson.D{{Key: "createDate", Value: -1}, {Key: "userId", Value: 1}})))

	// The live index now lists its keys in the new order
	cursor, err := collection.Indexes().List(ctx)
	require.NoError(t, err)

	var indexes []bson.Raw
	require.NoError(t, cursor.All(ctx, &indexes))

	for _, index := range indexes {
		if index.Lookup("name").StringValue() == "idx_Example_Compound" {
			elements, err := index.Lookup("key").Document().Elements()
			require.NoError(t, err)
			require.NotEmpty(t, elements)
			require.Equal(t, "createDate", elements[0].Key())
			return
		}
	}

	t.Fatal("the compound index is missing")
}
