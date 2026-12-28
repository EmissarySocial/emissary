package sync

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// insertTestJWTKey writes one raw JWT key, as two racing servers could have before the unique index
func insertTestJWTKey(t *testing.T, database *mongo.Database, keyName string) primitive.ObjectID {

	t.Helper()

	keyID := primitive.NewObjectID()

	_, err := database.Collection("JWT").InsertOne(context.Background(), bson.M{
		"_id":        keyID,
		"keyName":    keyName,
		"algorithm":  "PLAINTEXT",
		"encrypted":  keyID.Hex(),
		"deleteDate": 0,
	})

	require.NoError(t, err)
	return keyID
}

// TestJWTIndex_DeduplicatesAndBuilds verifies that duplicate keys are removed, oldest first,
// and that the unique index then refuses another key with the same name
func TestJWTIndex_DeduplicatesAndBuilds(t *testing.T) {

	database := newResponseTestDatabase(t)
	ctx := context.Background()

	// Two servers stored the same day's key, and a different day has one key
	oldest := insertTestJWTKey(t, database, "20261024")
	insertTestJWTKey(t, database, "20261024")
	insertTestJWTKey(t, database, "20261024")
	single := insertTestJWTKey(t, database, "20261025")

	require.NoError(t, JWT(ctx, database))

	// One key survives under each name, and it is the oldest
	cursor, err := database.Collection("JWT").Find(ctx, bson.M{})
	require.NoError(t, err)

	remaining := make([]struct {
		KeyID primitive.ObjectID `bson:"_id"`
	}, 0)

	require.NoError(t, cursor.All(ctx, &remaining))
	require.Len(t, remaining, 2)
	require.ElementsMatch(t, []primitive.ObjectID{oldest, single}, []primitive.ObjectID{remaining[0].KeyID, remaining[1].KeyID})

	// The unique index exists, and refuses a second key with the same name
	indexed, err := indexExists(ctx, database.Collection("JWT"), jwtKeyNameIndex)
	require.NoError(t, err)
	require.True(t, indexed)

	_, err = database.Collection("JWT").InsertOne(ctx, bson.M{"_id": primitive.NewObjectID(), "keyName": "20261024"})
	require.True(t, mongo.IsDuplicateKeyError(err), "expected a duplicate key error, got %v", err)

	// A second sync finds nothing to do
	require.NoError(t, JWT(ctx, database))
}
