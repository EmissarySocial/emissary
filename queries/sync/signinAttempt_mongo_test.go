package sync

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestSigninAttemptIndex_ServesBothCounts verifies that the signin lockout's two counts, one exact and one
// sent with data-mongo's CaseSensitive(false) collation, are each answered from an index (BUG-005917)
func TestSigninAttemptIndex_ServesBothCounts(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("SigninAttempt")
	ctx := context.Background()

	require.NoError(t, SigninAttempt(ctx, database))

	// A few rows, so that the planner has something to choose between
	now := time.Now().UnixMilli()
	for index := range 20 {
		_, err := collection.InsertOne(ctx, bson.M{
			"_id":        primitive.NewObjectID(),
			"key":        fmt.Sprintf("login:member%d", index),
			"createDate": now,
		})
		require.NoError(t, err)
	}

	// explain returns the winning plan for a count with the provided collation, or none
	explain := func(key string, collation bson.M) string {

		count := bson.D{
			{Key: "count", Value: "SigninAttempt"},
			{Key: "query", Value: bson.M{
				"key":        key,
				"createDate": bson.M{"$gt": now - 60000},
			}},
		}

		if collation != nil {
			count = append(count, bson.E{Key: "collation", Value: collation})
		}

		plan := bson.M{}
		command := bson.D{{Key: "explain", Value: count}, {Key: "verbosity", Value: "queryPlanner"}}
		require.NoError(t, database.RunCommand(ctx, command).Decode(&plan))

		queryPlanner, isMap := plan["queryPlanner"].(bson.M)
		require.True(t, isMap, "explain returned no query planner")

		winningPlan, err := bson.MarshalExtJSON(queryPlanner["winningPlan"], false, false)
		require.NoError(t, err)

		return string(winningPlan)
	}

	// The count of an account's counter, which service.SterankoSigninService sends exactly
	exact := explain("user:"+primitive.NewObjectID().Hex(), nil)
	require.Contains(t, exact, `"idx_SigninAttempt_Key"`)
	require.NotContains(t, exact, "COLLSCAN")

	// The count of a typed login, which ignores case
	folded := explain("login:MEMBER7", bson.M{"locale": "en", "strength": 2})
	require.Contains(t, folded, "idx_SigninAttempt_Key_Folded")
	require.NotContains(t, folded, "COLLSCAN")
}

// TestSigninAttemptIndex_ExpiresAttempts verifies that MongoDB deletes each attempt when its
// expiresAt passes, so a counter nobody tries again is not kept forever
func TestSigninAttemptIndex_ExpiresAttempts(t *testing.T) {

	database := newResponseTestDatabase(t)
	ctx := context.Background()

	require.NoError(t, SigninAttempt(ctx, database))

	// Find the TTL index among the collection's indexes
	cursor, err := database.Collection("SigninAttempt").Indexes().List(ctx)
	require.NoError(t, err)

	indexes := []bson.M{}
	require.NoError(t, cursor.All(ctx, &indexes))

	for _, index := range indexes {
		if index["name"] == "idx_SigninAttempt_Expires" {
			require.Equal(t, bson.M{"expiresAt": int32(1)}, index["key"])
			require.EqualValues(t, 0, index["expireAfterSeconds"])
			return
		}
	}

	require.Fail(t, "idx_SigninAttempt_Expires was not built")
}
