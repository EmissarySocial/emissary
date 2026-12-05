package sync

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// These tests drive the Stream token index against a REAL MongoDB, because what they guard is
// Mongo's own behavior: whether the unique index refuses a second writer, and what its partial filter excludes.

// insertStreamToken writes one raw Stream document.  An empty token is omitted, as model.Stream's
// `bson:",omitempty"` tag causes the real writer to omit it.
func insertStreamToken(t *testing.T, collection *mongo.Collection, streamID primitive.ObjectID, token string, createDate int64, deleteDate int64) {

	t.Helper()

	document := bson.M{"_id": streamID, "createDate": createDate, "deleteDate": deleteDate}

	if token != "" {
		document["token"] = token
	}

	_, err := collection.InsertOne(context.Background(), document)
	require.NoError(t, err)
}

// TestStreamTokenIndex_DeletedStreamsReleaseTheirToken confirms that a deleted Stream's token can be used
// again, and that two live Streams still cannot share one.
func TestStreamTokenIndex_DeletedStreamsReleaseTheirToken(t *testing.T) {

	database := newResponseTestDatabase(t)
	ctx := context.Background()
	collection := database.Collection("Stream")

	require.NoError(t, Stream(ctx, database))

	insertStreamToken(t, collection, primitive.NewObjectID(), "about", 100, 999)
	insertStreamToken(t, collection, primitive.NewObjectID(), "about", 200, 0)

	_, err := collection.InsertOne(ctx, bson.M{"_id": primitive.NewObjectID(), "token": "about", "createDate": 300, "deleteDate": 0})
	require.True(t, mongo.IsDuplicateKeyError(err), "a second live Stream must not take the token")
}

// TestStreamTokenIndex_TwoWritersShareOneToken races two writers that share nothing but the database,
// and confirms that exactly one of them takes each token.
func TestStreamTokenIndex_TwoWritersShareOneToken(t *testing.T) {

	database := newResponseTestDatabase(t)
	ctx := context.Background()

	require.NoError(t, Stream(ctx, database))

	// The second writer gets its own client, as a second server would
	connectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	otherClient, err := mongo.Connect(connectCtx, options.Client().ApplyURI(responseTestConnection))
	require.NoError(t, err)
	t.Cleanup(func() { _ = otherClient.Disconnect(context.Background()) })

	writers := []*mongo.Collection{
		database.Collection("Stream"),
		otherClient.Database(database.Name()).Collection("Stream"),
	}

	for round := range 20 {

		token := fmt.Sprintf("race-%d", round)
		results := make(chan error, len(writers))

		for _, writer := range writers {
			go func() {
				_, err := writer.InsertOne(ctx, bson.M{"_id": primitive.NewObjectID(), "token": token, "createDate": 100, "deleteDate": 0})
				results <- err
			}()
		}

		successes := 0

		for range writers {

			err := <-results

			if err == nil {
				successes++
				continue
			}

			require.True(t, mongo.IsDuplicateKeyError(err), "the losing writer must see a duplicate key, not %v", err)
		}

		require.Equal(t, 1, successes, "exactly one writer takes %q", token)
	}
}

// TestStream_Indexes pins every index that Stream declares
func TestStream_Indexes(t *testing.T) {

	database := newResponseTestDatabase(t)

	require.NoError(t, Stream(context.Background(), database))

	outbox := bson.M{"deleteDate": int32(0), "isOutbox": true}

	require.Equal(t, map[string]toolsIndex{
		"idx_Stream_Recycle": toolsRecycleIndex(),
		"idx_Stream_Parent": {
			Key:                     bson.D{{Key: "parentId", Value: int32(1)}, {Key: "rank", Value: int32(1)}},
			PartialFilterExpression: toolsLive(),
		},
		"idx_Stream_Token": {
			Key:                     bson.D{{Key: "token", Value: int32(1)}},
			Unique:                  true,
			PartialFilterExpression: toolsLive(),
		},
		"idx_Stream_PublishDate": {
			Key:                     bson.D{{Key: "publishDate", Value: int32(-1)}},
			PartialFilterExpression: toolsLive(),
		},
		"idx_Stream_InReplyTo": {
			Key:                     bson.D{{Key: "inReplyTo", Value: int32(1)}, {Key: "publishDate", Value: int32(1)}},
			PartialFilterExpression: toolsLive(),
		},
		"idx_Stream_AttributedTo": {
			Key:                     bson.D{{Key: "attributedTo.userId", Value: int32(1)}, {Key: "publishDate", Value: int32(1)}},
			PartialFilterExpression: toolsLive(),
		},
		"idx_Stream_OutboxByAuthor": {
			Key:                     bson.D{{Key: "attributedTo.userId", Value: int32(1)}, {Key: "createDate", Value: int32(-1)}},
			PartialFilterExpression: outbox,
		},
		"idx_Stream_OutboxByDate": {
			Key:                     bson.D{{Key: "createDate", Value: int32(-1)}},
			PartialFilterExpression: outbox,
		},
		"idx_Stream_Privileges": {
			Key:                     bson.D{{Key: "privilegeIds", Value: int32(1)}},
			PartialFilterExpression: toolsLive(),
		},
	}, toolsIndexes(t, database.Collection("Stream")))

	toolsRequireSyncIsStable(t, database, "Stream", Stream)
}

// TestStream_TokenEdges pins how the unique token index treats missing, empty, and near-equal tokens
func TestStream_TokenEdges(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("Stream")
	ctx := context.Background()

	require.NoError(t, Stream(ctx, database))

	// insert writes one live Stream with the given token, or none when the value is nil
	insert := func(token any) error {
		document := bson.M{"_id": primitive.NewObjectID(), "deleteDate": 0}

		if token != nil {
			document["token"] = token
		}

		_, err := collection.InsertOne(ctx, document)
		return err
	}

	// A missing token is one value, so only one live Stream may omit it
	require.NoError(t, insert(nil))
	require.True(t, mongo.IsDuplicateKeyError(insert(nil)))

	// An explicit null is the same value as a missing token
	require.True(t, mongo.IsDuplicateKeyError(insert(primitive.Null{})))

	// The empty string is a value of its own
	require.NoError(t, insert(""))
	require.True(t, mongo.IsDuplicateKeyError(insert("")))

	// Tokens are compared byte for byte
	require.NoError(t, insert("about"))
	require.NoError(t, insert("About"))
	require.NoError(t, insert("about "))
	require.NoError(t, insert("ａbout"))
	require.True(t, mongo.IsDuplicateKeyError(insert("about")))

	// Any number of other Streams may share a parent, a publish date, and an author
	for range 3 {
		_, err := collection.InsertOne(ctx, bson.M{
			"_id": primitive.NewObjectID(), "token": primitive.NewObjectID().Hex(), "deleteDate": 0,
			"parentId": primitive.NilObjectID, "rank": 1, "publishDate": 100, "inReplyTo": "https://example.com/1",
			"attributedTo": bson.M{"userId": primitive.NilObjectID}, "createDate": 100, "isOutbox": true,
		})
		require.NoError(t, err)
	}
}

// TestStream_CanceledContext pins that a sync that cannot list the indexes returns the error and builds nothing
func TestStream_CanceledContext(t *testing.T) {

	database := newResponseTestDatabase(t)

	require.ErrorIs(t, Stream(toolsCanceled(), database), context.Canceled)
	require.Empty(t, toolsIndexes(t, database.Collection("Stream")))
}
