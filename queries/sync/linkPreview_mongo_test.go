package sync

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// TestLinkPreview_Indexes pins the single TTL index that LinkPreview declares
func TestLinkPreview_Indexes(t *testing.T) {

	database := newResponseTestDatabase(t)

	require.NoError(t, LinkPreview(context.Background(), database))

	zero := int32(0)

	require.Equal(t, map[string]toolsIndex{
		"idx_LinkPreview_Expires": {
			Key:                bson.D{{Key: "expiresAt", Value: int32(1)}},
			ExpireAfterSeconds: &zero,
		},
	}, toolsIndexes(t, database.Collection("LinkPreview")))

	toolsRequireSyncIsStable(t, database, "LinkPreview", LinkPreview)
}

// TestLinkPreview_NoUniquenessAndNoRecycleIndex pins that the cache accepts repeats and has no soft-delete index
func TestLinkPreview_NoUniquenessAndNoRecycleIndex(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("LinkPreview")
	ctx := context.Background()

	require.NoError(t, LinkPreview(ctx, database))

	expiresAt := time.Now().Add(time.Hour)

	// The same URL and the same expiry may be stored twice, and expiresAt may be missing or not a date
	for _, document := range []bson.M{
		{"_id": primitive.NewObjectID(), "url": "https://example.com/1", "expiresAt": expiresAt},
		{"_id": primitive.NewObjectID(), "url": "https://example.com/1", "expiresAt": expiresAt},
		{"_id": primitive.NewObjectID(), "url": "https://example.com/1"},
		{"_id": primitive.NewObjectID(), "url": "https://example.com/1", "expiresAt": "not a date"},
		{"_id": primitive.NewObjectID(), "url": "https://example.com/1", "expiresAt": int64(0)},
	} {
		_, err := collection.InsertOne(ctx, document)
		require.NoError(t, err)
	}

	require.NotContains(t, toolsIndexes(t, collection), "idx_LinkPreview_Recycle")
}

// TestLinkPreview_ReplacesAnIndexWithAnotherExpiry pins that a TTL of the wrong length is rebuilt
func TestLinkPreview_ReplacesAnIndexWithAnotherExpiry(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("LinkPreview")
	ctx := context.Background()

	_, err := collection.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "expiresAt", Value: 1}},
		Options: options.Index().SetName("idx_LinkPreview_Expires").SetExpireAfterSeconds(3600),
	})
	require.NoError(t, err)

	require.NoError(t, LinkPreview(ctx, database))

	indexes := toolsIndexes(t, collection)
	require.Len(t, indexes, 1)
	require.NotNil(t, indexes["idx_LinkPreview_Expires"].ExpireAfterSeconds)
	require.Equal(t, int32(0), *indexes["idx_LinkPreview_Expires"].ExpireAfterSeconds)
}

// TestLinkPreview_CanceledContext pins that a sync that cannot list the indexes returns the error and builds nothing
func TestLinkPreview_CanceledContext(t *testing.T) {

	database := newResponseTestDatabase(t)

	require.ErrorIs(t, LinkPreview(toolsCanceled(), database), context.Canceled)
	require.Empty(t, toolsIndexes(t, database.Collection("LinkPreview")))
}
