package sync

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// TestDeleteLookupIndexes verifies that each lookup an inbound Delete makes across Users is
// answered from its own index, and not by reading the collection
func TestDeleteLookupIndexes(t *testing.T) {

	const remoteURL = "https://remote.social/users/alice"

	tests := []struct {
		collection string
		sync       func(context.Context, *mongo.Database) error
		field      string
		index      string
	}{
		{collection: "Follower", sync: Follower, field: "actor.profileUrl", index: "idx_Follower_Actor"},
		{collection: "Following", sync: Following, field: "profileUrl", index: "idx_Following_Profile"},
		{collection: "Notification", sync: Notification, field: "objectUrl", index: "idx_Notification_Object"},
	}

	for _, test := range tests {
		t.Run(test.collection, func(t *testing.T) {

			database := newResponseTestDatabase(t)
			ctx := context.Background()

			require.NoError(t, test.sync(ctx, database))

			// A few rows, so that the planner has something to choose between
			for range 20 {
				_, err := database.Collection(test.collection).InsertOne(ctx, bson.M{
					"_id":         primitive.NewObjectID(),
					"userId":      primitive.NewObjectID(),
					"parentId":    primitive.NewObjectID(),
					"profileUrl":  "https://remote.social/users/" + primitive.NewObjectID().Hex(),
					"actor":       bson.M{"profileUrl": "https://remote.social/users/" + primitive.NewObjectID().Hex()},
					"objectUrl":   "https://remote.social/notes/" + primitive.NewObjectID().Hex(),
					"deleteDate":  0,
					"createDate":  int64(1),
					"description": test.collection,
				})
				require.NoError(t, err)
			}

			// The same filter that the service sends: the field, and only live rows
			winningPlan := explainFind(t, database, test.collection, bson.M{test.field: remoteURL, "deleteDate": 0})

			require.Contains(t, winningPlan, test.index)
			require.NotContains(t, winningPlan, "COLLSCAN")
		})
	}
}

// explainFind returns the winning query plan for a find on one collection, as extended JSON
func explainFind(t *testing.T, database *mongo.Database, collection string, filter bson.M) string {

	t.Helper()

	command := bson.D{
		{Key: "explain", Value: bson.D{
			{Key: "find", Value: collection},
			{Key: "filter", Value: filter},
			{Key: "limit", Value: 1},
		}},
		{Key: "verbosity", Value: "queryPlanner"},
	}

	plan := bson.M{}
	require.NoError(t, database.RunCommand(context.Background(), command).Decode(&plan))

	queryPlanner, isMap := plan["queryPlanner"].(bson.M)
	require.True(t, isMap, "explain returned no queryPlanner")

	winningPlan, err := bson.MarshalExtJSON(queryPlanner["winningPlan"], false, false)
	require.NoError(t, err)

	return string(winningPlan)
}
