package sync

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// toolsInsertBookmark writes one raw Bookmark document and returns the insert error
func toolsInsertBookmark(collection *mongo.Collection, userID primitive.ObjectID, url any, deleteDate int64) error {

	document := bson.M{"_id": primitive.NewObjectID(), "userId": userID, "deleteDate": deleteDate}

	if url != nil {
		document["url"] = url
	}

	_, err := collection.InsertOne(context.Background(), document)
	return err
}

// TestBookmark_Indexes pins the two indexes that Bookmark declares
func TestBookmark_Indexes(t *testing.T) {

	database := newResponseTestDatabase(t)

	require.NoError(t, Bookmark(context.Background(), database))

	require.Equal(t, map[string]toolsIndex{
		"idx_Bookmark_Recycle": toolsRecycleIndex(),
		"idx_Bookmark_UserURL": {
			Key:                     bson.D{{Key: "userId", Value: int32(1)}, {Key: "url", Value: int32(1)}},
			Unique:                  true,
			PartialFilterExpression: toolsLive(),
		},
	}, toolsIndexes(t, database.Collection("Bookmark")))

	toolsRequireSyncIsStable(t, database, "Bookmark", Bookmark)
}

// TestBookmark_OneLiveBookmarkPerUserPerPost pins what the unique index refuses and what it lets through
func TestBookmark_OneLiveBookmarkPerUserPerPost(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("Bookmark")

	require.NoError(t, Bookmark(context.Background(), database))

	userID := primitive.NewObjectID()
	otherID := primitive.NewObjectID()

	const url = "https://example.com/notes/1"

	require.NoError(t, toolsInsertBookmark(collection, userID, url, 0))

	// RULE: A second live bookmark of the same post by the same User is refused
	require.True(t, mongo.IsDuplicateKeyError(toolsInsertBookmark(collection, userID, url, 0)))

	// Another User, another post, and a deleted copy are all allowed
	require.NoError(t, toolsInsertBookmark(collection, otherID, url, 0))
	require.NoError(t, toolsInsertBookmark(collection, userID, "https://example.com/notes/2", 0))
	require.NoError(t, toolsInsertBookmark(collection, userID, url, 999))
	require.NoError(t, toolsInsertBookmark(collection, userID, url, 1000))

	// URLs are compared byte for byte
	require.NoError(t, toolsInsertBookmark(collection, userID, "https://EXAMPLE.com/notes/1", 0))
	require.NoError(t, toolsInsertBookmark(collection, userID, url+"/", 0))
	require.NoError(t, toolsInsertBookmark(collection, userID, "", 0))
	require.True(t, mongo.IsDuplicateKeyError(toolsInsertBookmark(collection, userID, "", 0)))

	// A missing url counts as one value, so a User may have only one live bookmark without it
	require.NoError(t, toolsInsertBookmark(collection, userID, nil, 0))
	require.True(t, mongo.IsDuplicateKeyError(toolsInsertBookmark(collection, userID, nil, 0)))
}

// TestBookmark_DeleteDateTypeDecidesMembership pins that only an integer zero counts as live
func TestBookmark_DeleteDateTypeDecidesMembership(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("Bookmark")
	ctx := context.Background()

	require.NoError(t, Bookmark(ctx, database))

	userID := primitive.NewObjectID()

	// insert writes one Bookmark with the given deleteDate, or none when the value is nil
	insert := func(deleteDate any) error {
		document := bson.M{"_id": primitive.NewObjectID(), "userId": userID, "url": "https://example.com/notes/1"}

		if deleteDate != nil {
			document["deleteDate"] = deleteDate
		}

		_, err := collection.InsertOne(ctx, document)
		return err
	}

	// A record with no deleteDate at all is outside the index, so duplicates are allowed
	require.NoError(t, insert(nil))
	require.NoError(t, insert(nil))

	// Every numeric zero is the same value to MongoDB
	require.NoError(t, insert(int64(0)))
	require.True(t, mongo.IsDuplicateKeyError(insert(int32(0))))
	require.True(t, mongo.IsDuplicateKeyError(insert(float64(0))))
}

// TestBookmark_DropsIndexesItDoesNotDeclare pins that a sync removes a stray index and rebuilds a changed one
func TestBookmark_DropsIndexesItDoesNotDeclare(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("Bookmark")
	ctx := context.Background()

	// A stray index, and an index with a declared name but the wrong definition
	_, err := collection.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "stray", Value: 1}}, Options: options.Index().SetName("idx_Bookmark_Stray")},
		{Keys: bson.D{{Key: "url", Value: 1}}, Options: options.Index().SetName("idx_Bookmark_UserURL")},
	})
	require.NoError(t, err)

	require.NoError(t, Bookmark(ctx, database))

	indexes := toolsIndexes(t, collection)
	require.Len(t, indexes, 2)
	require.NotContains(t, indexes, "idx_Bookmark_Stray")
	require.Equal(t, bson.D{{Key: "userId", Value: int32(1)}, {Key: "url", Value: int32(1)}}, indexes["idx_Bookmark_UserURL"].Key)
	require.True(t, indexes["idx_Bookmark_UserURL"].Unique)
}

// TestBookmark_ExistingDuplicatesBlockTheIndexSilently pins that a unique index that cannot be built is reported, not returned
func TestBookmark_ExistingDuplicatesBlockTheIndexSilently(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("Bookmark")

	userID := primitive.NewObjectID()
	require.NoError(t, toolsInsertBookmark(collection, userID, "https://example.com/notes/1", 0))
	require.NoError(t, toolsInsertBookmark(collection, userID, "https://example.com/notes/1", 0))

	// Looks wrong: the caller is told the sync worked, and the rule is not enforced
	require.NoError(t, Bookmark(context.Background(), database))

	indexes := toolsIndexes(t, collection)
	require.Contains(t, indexes, "idx_Bookmark_Recycle")
	require.NotContains(t, indexes, "idx_Bookmark_UserURL")
	require.NoError(t, toolsInsertBookmark(collection, userID, "https://example.com/notes/1", 0))
}

// TestBookmark_CanceledContext pins that a sync that cannot list the indexes returns the error and builds nothing
func TestBookmark_CanceledContext(t *testing.T) {

	database := newResponseTestDatabase(t)

	require.ErrorIs(t, Bookmark(toolsCanceled(), database), context.Canceled)
	require.Empty(t, toolsIndexes(t, database.Collection("Bookmark")))
}
