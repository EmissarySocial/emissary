package sync

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// These tests drive the one-key-per-actor index against a REAL MongoDB, because what they guard is
// Mongo's own behavior: whether the unique index builds, and what it refuses.

// insertEncryptionKey writes one EncryptionKey row straight into the collection
func insertEncryptionKey(collection *mongo.Collection, parentType string, parentID primitive.ObjectID, deleteDate int64) (primitive.ObjectID, error) {

	encryptionKeyID := primitive.NewObjectID()

	_, err := collection.InsertOne(context.Background(), bson.M{
		"_id":        encryptionKeyID,
		"parentType": parentType,
		"parentId":   parentID,
		"deleteDate": deleteDate,
	})

	return encryptionKeyID, err
}

// TestEncryptionKeyParentIndex_OneLiveKeyPerActor confirms that an actor has one live key, while
// another kind of actor with the same ID, and a deleted key, are left out
func TestEncryptionKeyParentIndex_OneLiveKeyPerActor(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("EncryptionKey")

	require.NoError(t, EncryptionKey(context.Background(), database))

	userID := primitive.NewObjectID()

	_, err := insertEncryptionKey(collection, "User", userID, 0)
	require.NoError(t, err)

	// RULE: A second live key for the same actor is refused
	_, err = insertEncryptionKey(collection, "User", userID, 0)
	require.True(t, mongo.IsDuplicateKeyError(err), "a second live key must be refused, not %v", err)

	// The Application and search actors share the zero ID, and are told apart by type
	_, err = insertEncryptionKey(collection, "Application", primitive.NilObjectID, 0)
	require.NoError(t, err)

	_, err = insertEncryptionKey(collection, "SearchDomain", primitive.NilObjectID, 0)
	require.NoError(t, err)

	// A deleted key releases its actor
	_, err = insertEncryptionKey(collection, "Stream", userID, 999)
	require.NoError(t, err)

	_, err = insertEncryptionKey(collection, "Stream", userID, 0)
	require.NoError(t, err)
}

// TestDeduplicateEncryptionKeys confirms that the index sync tolerates duplicate keys without
// building the unique index, and that the repair then keeps the oldest key and builds it
func TestDeduplicateEncryptionKeys(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("EncryptionKey")
	ctx := context.Background()

	userID := primitive.NewObjectID()
	otherID := primitive.NewObjectID()

	// Three keys for one actor, and one for another, written before any index
	oldest, err := insertEncryptionKey(collection, "User", userID, 0)
	require.NoError(t, err)

	newer, err := insertEncryptionKey(collection, "User", userID, 0)
	require.NoError(t, err)

	newest, err := insertEncryptionKey(collection, "User", userID, 0)
	require.NoError(t, err)

	other, err := insertEncryptionKey(collection, "User", otherID, 0)
	require.NoError(t, err)

	// A deleted key is not a duplicate of anything
	deleted, err := insertEncryptionKey(collection, "User", otherID, 999)
	require.NoError(t, err)

	// RULE: The sync at startup removes nothing.  Its unique index fails to build, which it
	// reports and survives, and every other index is still built.
	require.NoError(t, EncryptionKey(ctx, database))

	indexed, err := indexExists(ctx, collection, encryptionKeyParentIndex)
	require.NoError(t, err)
	require.False(t, indexed)

	indexed, err = indexExists(ctx, collection, "idx_EncryptionKey_Parent")
	require.NoError(t, err)
	require.True(t, indexed)

	require.Equal(t, int64(0), deleteDateOf(t, collection, newest))

	// The repair keeps the oldest key of each actor, and deletes the others without removing them
	count, err := DeduplicateEncryptionKeys(ctx, database)
	require.NoError(t, err)
	require.Equal(t, 2, count)

	require.Equal(t, int64(0), deleteDateOf(t, collection, oldest))
	require.NotEqual(t, int64(0), deleteDateOf(t, collection, newer))
	require.NotEqual(t, int64(0), deleteDateOf(t, collection, newest))
	require.Equal(t, int64(0), deleteDateOf(t, collection, other))
	require.Equal(t, int64(999), deleteDateOf(t, collection, deleted))

	// ...and builds the index, which now refuses a second key
	indexed, err = indexExists(ctx, collection, encryptionKeyParentIndex)
	require.NoError(t, err)
	require.True(t, indexed)

	_, err = insertEncryptionKey(collection, "User", userID, 0)
	require.True(t, mongo.IsDuplicateKeyError(err))

	// A second run finds the index, and changes nothing
	count, err = DeduplicateEncryptionKeys(ctx, database)
	require.NoError(t, err)
	require.Zero(t, count)

	// A later start keeps the index
	require.NoError(t, EncryptionKey(ctx, database))

	indexed, err = indexExists(ctx, collection, encryptionKeyParentIndex)
	require.NoError(t, err)
	require.True(t, indexed)
}

// TestDeduplicateEncryptionKeys_NothingToRemove confirms that a collection with no duplicates,
// and one with no keys at all, gets its index
func TestDeduplicateEncryptionKeys_NothingToRemove(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("EncryptionKey")
	ctx := context.Background()

	count, err := DeduplicateEncryptionKeys(ctx, database)
	require.NoError(t, err)
	require.Zero(t, count)

	indexed, err := indexExists(ctx, collection, encryptionKeyParentIndex)
	require.NoError(t, err)
	require.True(t, indexed)
}
