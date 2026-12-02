package upgrades

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/queries/sync"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// insertVersion42Key stores one EncryptionKey row with the provided properties, and returns its ID.
// A nil algorithm leaves the property out, as a row written before keys named theirs.
func insertVersion42Key(t *testing.T, database *mongo.Database, parentID primitive.ObjectID, algorithm any, deleteDate int64) primitive.ObjectID {

	t.Helper()

	encryptionKeyID := primitive.NewObjectID()

	record := bson.M{
		"_id":        encryptionKeyID,
		"parentType": "User",
		"parentId":   parentID,
		"publicPEM":  "kept",
		"deleteDate": deleteDate,
	}

	if algorithm != nil {
		record["algorithm"] = algorithm
	}

	_, err := database.Collection("EncryptionKey").InsertOne(context.Background(), record)
	require.NoError(t, err)

	return encryptionKeyID
}

// loadVersion42Key reads one EncryptionKey row back as a plain map
func loadVersion42Key(t *testing.T, database *mongo.Database, encryptionKeyID primitive.ObjectID) bson.M {

	t.Helper()

	result := bson.M{}
	err := database.Collection("EncryptionKey").FindOne(context.Background(), bson.M{"_id": encryptionKeyID}).Decode(&result)
	require.NoError(t, err)

	return result
}

// TestVersion42 confirms that every key with no algorithm becomes an RSA key, that a named key
// is left alone, and that a second run changes nothing
func TestVersion42(t *testing.T) {

	database := newUpgradeTestDatabase(t)
	ctx := context.Background()

	missing := insertVersion42Key(t, database, primitive.NewObjectID(), nil, 0)
	empty := insertVersion42Key(t, database, primitive.NewObjectID(), "", 0)
	deleted := insertVersion42Key(t, database, primitive.NewObjectID(), nil, 1234)

	actorID := primitive.NewObjectID()
	rsaKey := insertVersion42Key(t, database, actorID, "RSA", 0)
	edKey := insertVersion42Key(t, database, actorID, "Ed25519", 0)

	require.NoError(t, Version42(ctx, database))

	for _, encryptionKeyID := range []primitive.ObjectID{missing, empty, rsaKey} {
		row := loadVersion42Key(t, database, encryptionKeyID)
		require.Equal(t, "RSA", row["algorithm"])
		require.EqualValues(t, 0, row["deleteDate"])
		require.Equal(t, "kept", row["publicPEM"])
	}

	// A deleted row is named, and stays deleted
	row := loadVersion42Key(t, database, deleted)
	require.Equal(t, "RSA", row["algorithm"])
	require.EqualValues(t, 1234, row["deleteDate"])

	// RULE: An Ed25519 key is never renamed
	row = loadVersion42Key(t, database, edKey)
	require.Equal(t, "Ed25519", row["algorithm"])
	require.EqualValues(t, 0, row["deleteDate"])

	// A second run finds nothing to do
	require.NoError(t, Version42(ctx, database))

	count, err := database.Collection("EncryptionKey").CountDocuments(ctx, bson.M{"algorithm": "RSA", "deleteDate": 0})
	require.NoError(t, err)
	require.EqualValues(t, 3, count)
}

// TestVersion42_OlderKeyWins confirms that an RSA key made beside an unnamed one is removed, so
// that the actor keeps the key other servers already hold, even with the unique index in place
func TestVersion42_OlderKeyWins(t *testing.T) {

	database := newUpgradeTestDatabase(t)
	ctx := context.Background()

	// The index allows an unnamed key and an RSA key for one actor, and refuses two RSA keys
	require.NoError(t, sync.EncryptionKey(ctx, database))

	actorID := primitive.NewObjectID()
	original := insertVersion42Key(t, database, actorID, nil, 0)
	replacement := insertVersion42Key(t, database, actorID, "RSA", 0)
	edKey := insertVersion42Key(t, database, actorID, "Ed25519", 0)

	require.NoError(t, Version42(ctx, database))

	row := loadVersion42Key(t, database, original)
	require.Equal(t, "RSA", row["algorithm"])
	require.EqualValues(t, 0, row["deleteDate"])

	row = loadVersion42Key(t, database, replacement)
	require.NotEqualValues(t, 0, row["deleteDate"])

	row = loadVersion42Key(t, database, edKey)
	require.EqualValues(t, 0, row["deleteDate"])
}

// TestVersion42_KeyMadeBetweenSteps confirms that a key made after the slot removed the
// replacements stops the rename with a duplicate key, and that the slot then finishes the work
func TestVersion42_KeyMadeBetweenSteps(t *testing.T) {

	database := newUpgradeTestDatabase(t)
	ctx := context.Background()
	collection := database.Collection("EncryptionKey")

	require.NoError(t, sync.EncryptionKey(ctx, database))

	actorID := primitive.NewObjectID()
	original := insertVersion42Key(t, database, actorID, nil, 0)
	other := insertVersion42Key(t, database, primitive.NewObjectID(), nil, 0)

	// The slot's first step finds nothing to remove
	removed, err := version42RemoveReplacements(ctx, collection)
	require.NoError(t, err)
	require.Zero(t, removed)

	// A server then looks for the actor's RSA key, finds none, and makes one
	replacement := insertVersion42Key(t, database, actorID, "RSA", 0)

	// RULE: The index refuses the rename, and the error says so in a form the slot can read
	_, err = version42NameAlgorithms(ctx, collection)
	require.Error(t, err)
	require.True(t, mongo.IsDuplicateKeyError(err))

	// The whole slot removes the new key, and names every key that was left
	require.NoError(t, Version42(ctx, database))

	row := loadVersion42Key(t, database, original)
	require.Equal(t, "RSA", row["algorithm"])
	require.EqualValues(t, 0, row["deleteDate"])

	row = loadVersion42Key(t, database, replacement)
	require.NotEqualValues(t, 0, row["deleteDate"])

	row = loadVersion42Key(t, database, other)
	require.Equal(t, "RSA", row["algorithm"])

	unnamed, err := collection.CountDocuments(ctx, bson.M{"algorithm": bson.M{"$in": bson.A{nil, ""}}})
	require.NoError(t, err)
	require.Zero(t, unnamed)
}
