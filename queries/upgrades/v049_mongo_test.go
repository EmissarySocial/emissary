package upgrades

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestVersion49 confirms that only failed and paused feed Followings are asked to connect again,
// each within the span, that retired methods become POLL, and that a second run changes nothing
func TestVersion49(t *testing.T) {

	database := newUpgradeTestDatabase(t)
	ctx := context.Background()
	collection := database.Collection("Following")
	farFuture := time.Now().Add(90 * 24 * time.Hour).Unix()

	// insert stores one Following with the given method, status, and delete date
	insert := func(method any, status string, deleteDate int64) primitive.ObjectID {
		t.Helper()
		followingID := primitive.NewObjectID()
		record := bson.M{"_id": followingID, "status": status, "nextPoll": farFuture, "errorCount": 7, "deleteDate": deleteDate}
		if method != nil {
			record["method"] = method
		}
		_, err := collection.InsertOne(ctx, record)
		require.NoError(t, err)
		return followingID
	}

	// load reads one Following back as a plain map
	load := func(followingID primitive.ObjectID) bson.M {
		t.Helper()
		result := bson.M{}
		require.NoError(t, collection.FindOne(ctx, bson.M{"_id": followingID}).Decode(&result))
		return result
	}

	paused := insert("POLL", "PAUSED", 0)
	failed := insert("POLL", "FAILURE", 0)
	retired := insert("WEBSUB", "PAUSED", 0)
	unnamed := insert(nil, "FAILURE", 0)

	healthy := insert("POLL", "SUCCESS", 0)
	gone := insert("POLL", "GONE", 0)
	blocked := insert("POLL", "BLOCKED", 0)
	activityPub := insert("ACTIVITYPUB", "PAUSED", 0)
	deleted := insert("POLL", "PAUSED", 1234)
	retiredHealthy := insert("RSS-CLOUD", "SUCCESS", 0)

	before := time.Now().Unix()
	require.NoError(t, Version49(ctx, database))
	after := time.Now().Unix()

	// Each failed feed Following waits for a poll inside the span, as a whole number of seconds
	for _, followingID := range []primitive.ObjectID{paused, failed, retired, unnamed} {
		row := load(followingID)
		require.Equal(t, "DO-RESUME", row["status"])
		require.EqualValues(t, 0, row["errorCount"])

		nextPoll, isLong := row["nextPoll"].(int64)
		require.True(t, isLong, "nextPoll is stored as %T", row["nextPoll"])
		require.GreaterOrEqual(t, nextPoll, before)
		require.Less(t, nextPoll, after+version49SpreadSeconds)
	}

	// Everything else keeps its status and its schedule
	for followingID, status := range map[primitive.ObjectID]string{healthy: "SUCCESS", gone: "GONE", blocked: "BLOCKED", activityPub: "PAUSED", deleted: "PAUSED", retiredHealthy: "SUCCESS"} {
		row := load(followingID)
		require.Equal(t, status, row["status"])
		require.EqualValues(t, farFuture, row["nextPoll"])
		require.EqualValues(t, 7, row["errorCount"])
	}

	// A retired method is renamed whatever the record's status, and the others are untouched
	require.Equal(t, "POLL", load(retired)["method"])
	require.Equal(t, "POLL", load(retiredHealthy)["method"])
	require.Equal(t, "ACTIVITYPUB", load(activityPub)["method"])
	require.NotContains(t, load(unnamed), "method")

	// A second run finds nothing left to resume, so no schedule moves
	schedule := load(paused)["nextPoll"]
	require.NoError(t, Version49(ctx, database))
	require.Equal(t, schedule, load(paused)["nextPoll"])
}
