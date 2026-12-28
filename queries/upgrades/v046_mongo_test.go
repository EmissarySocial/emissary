package upgrades

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// insertVersion46Stream stores one raw Stream with the provided properties
func insertVersion46Stream(t *testing.T, database *mongo.Database, record bson.M) primitive.ObjectID {

	t.Helper()

	streamID := primitive.NewObjectID()
	record["_id"] = streamID

	_, err := database.Collection("Stream").InsertOne(context.Background(), record)
	require.NoError(t, err)

	return streamID
}

// loadVersion46Stream reads one Stream back as a plain map
func loadVersion46Stream(t *testing.T, database *mongo.Database, streamID primitive.ObjectID) bson.M {

	t.Helper()

	result := bson.M{}
	err := database.Collection("Stream").FindOne(context.Background(), bson.M{"_id": streamID}).Decode(&result)
	require.NoError(t, err)

	return result
}

// TestVersion46 confirms a Mastodon post's warning moves from its label into its summary, that other
// Templates keep their titles, and that a second run changes nothing
func TestVersion46(t *testing.T) {

	database := newUpgradeTestDatabase(t)
	ctx := context.Background()

	warned := insertVersion46Stream(t, database, bson.M{"templateId": "outbox-message", "label": "Spoilers", "contentFingerprint": "abc", "content": bson.M{"html": "<p>The butler</p>"}})
	reply := insertVersion46Stream(t, database, bson.M{"templateId": "outbox-reply", "label": "Spoilers"})
	plain := insertVersion46Stream(t, database, bson.M{"templateId": "outbox-message", "contentFingerprint": "abc"})
	summarized := insertVersion46Stream(t, database, bson.M{"templateId": "outbox-message", "label": "Title", "summary": "Kept"})
	photo := insertVersion46Stream(t, database, bson.M{"templateId": "qwerty-photo", "label": "Sunset", "contentFingerprint": "abc"})

	for range 2 {

		require.NoError(t, Version46(ctx, database))

		warnedRow := loadVersion46Stream(t, database, warned)
		require.Equal(t, "Spoilers", warnedRow["summary"])
		require.Equal(t, true, warnedRow["sensitive"])
		require.NotContains(t, warnedRow, "label")
		require.NotContains(t, warnedRow, "contentFingerprint")
		require.Equal(t, bson.M{"html": "<p>The butler</p>"}, warnedRow["content"], "the rest of the row is left alone")

		replyRow := loadVersion46Stream(t, database, reply)
		require.Equal(t, "Spoilers", replyRow["summary"])
		require.Equal(t, true, replyRow["sensitive"])

		plainRow := loadVersion46Stream(t, database, plain)
		require.NotContains(t, plainRow, "sensitive")
		require.Equal(t, "abc", plainRow["contentFingerprint"])

		summarizedRow := loadVersion46Stream(t, database, summarized)
		require.Equal(t, "Title", summarizedRow["label"], "a post with its own summary is left alone")
		require.Equal(t, "Kept", summarizedRow["summary"])

		photoRow := loadVersion46Stream(t, database, photo)
		require.Equal(t, "Sunset", photoRow["label"], "other Templates keep their titles")
		require.NotContains(t, photoRow, "sensitive")
		require.Equal(t, "abc", photoRow["contentFingerprint"])
	}
}
