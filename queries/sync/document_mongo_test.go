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

// TestDocument_BackfillsActorID confirms that the first sync over a cache written by older code
// gives each row a zero actorId and swaps the unique index, and that a later sync leaves a row
// with no actorId alone.
func TestDocument_BackfillsActorID(t *testing.T) {

	ctx := context.Background()
	database := newResponseTestDatabase(t)
	collection := database.Collection("Document")

	// A cache as older code left it: the legacy index, and rows with no actorId
	_, err := collection.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "urls", Value: 1}},
		Options: options.Index().SetName(documentLegacyIndex).SetUnique(true),
	})
	require.NoError(t, err)

	_, err = collection.InsertMany(ctx, []any{
		bson.M{"urls": bson.A{"https://remote.social/notes/1"}},
		bson.M{"urls": bson.A{"https://remote.social/notes/2"}},
	})
	require.NoError(t, err)

	require.NoError(t, Document(ctx, database))

	count, err := collection.CountDocuments(ctx, bson.M{"actorId": primitive.NilObjectID})
	require.NoError(t, err)
	require.Equal(t, int64(2), count)

	isLegacy, err := indexExists(ctx, collection, documentLegacyIndex)
	require.NoError(t, err)
	require.False(t, isLegacy)

	isCurrent, err := indexExists(ctx, collection, "idx_Document_URLs_Actor")
	require.NoError(t, err)
	require.True(t, isCurrent)

	// A row that an older server writes afterward is not scanned for again
	_, err = collection.InsertOne(ctx, bson.M{"urls": bson.A{"https://remote.social/notes/3"}})
	require.NoError(t, err)
	require.NoError(t, Document(ctx, database))

	count, err = collection.CountDocuments(ctx, bson.M{"actorId": bson.M{"$exists": false}})
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
}
