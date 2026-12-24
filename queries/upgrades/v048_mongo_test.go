package upgrades

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestVersion48 confirms that an untyped Collection with no parent becomes a Context, that its
// `read` and `write` lists and a Stream's collections are untouched, and that a second run makes no change
func TestVersion48(t *testing.T) {

	database := newUpgradeTestDatabase(t)
	ctx := context.Background()
	collections := database.Collection("Collection")

	userID := primitive.NewObjectID()
	me := "https://example.com/@" + userID.Hex()
	bob := "https://remote.social/users/bob"

	untyped := primitive.NewObjectID()
	typed := primitive.NewObjectID()
	replies := primitive.NewObjectID()

	_, err := collections.InsertMany(ctx, []any{
		bson.M{"_id": untyped, "userId": userID, "read": bson.A{me}, "write": bson.A{me, bob}, "deleteDate": 0},
		bson.M{"_id": typed, "userId": userID, "collectionType": "Context", "read": bson.A{}, "write": bson.A{}, "deleteDate": 0},
		bson.M{"_id": replies, "userId": userID, "parentId": primitive.NewObjectID(), "collectionType": "Replies", "read": bson.A{"https://www.w3.org/ns/activitystreams#Public"}, "write": bson.A{me}, "deleteDate": 0},
	})
	require.NoError(t, err)

	load := func(collectionID primitive.ObjectID) bson.M {
		result := bson.M{}
		require.NoError(t, collections.FindOne(ctx, bson.M{"_id": collectionID}).Decode(&result))
		return result
	}

	for range 2 {

		require.NoError(t, Version48(ctx, database))

		// A Collection with no parent and no type is a direct context
		record := load(untyped)
		require.Equal(t, "Context", record["collectionType"])
		require.ElementsMatch(t, bson.A{me}, record["read"])
		require.ElementsMatch(t, bson.A{me, bob}, record["write"])

		require.Equal(t, "Context", load(typed)["collectionType"])

		// A Stream's collection is not a direct context
		record = load(replies)
		require.Equal(t, "Replies", record["collectionType"])
		require.Len(t, record["read"], 1)
	}
}
