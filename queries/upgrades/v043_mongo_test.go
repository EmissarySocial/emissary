package upgrades

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// insertVersion43Connection stores one raw UserConnection with the provided properties
func insertVersion43Connection(t *testing.T, database *mongo.Database, record bson.M) primitive.ObjectID {

	t.Helper()

	userConnectionID := primitive.NewObjectID()
	record["_id"] = userConnectionID

	_, err := database.Collection("UserConnection").InsertOne(context.Background(), record)
	require.NoError(t, err)

	return userConnectionID
}

// loadVersion43Connection reads one UserConnection back as a plain map
func loadVersion43Connection(t *testing.T, database *mongo.Database, userConnectionID primitive.ObjectID) bson.M {

	t.Helper()

	result := bson.M{}
	err := database.Collection("UserConnection").FindOne(context.Background(), bson.M{"_id": userConnectionID}).Decode(&result)
	require.NoError(t, err)

	return result
}

// TestVersion43 confirms that every status moves to stateId, that a newer status wins over an
// older stateId, that a row with no state becomes PENDING, and that a second run changes nothing
func TestVersion43(t *testing.T) {

	database := newUpgradeTestDatabase(t)
	ctx := context.Background()

	ready := insertVersion43Connection(t, database, bson.M{"status": model.UserConnectionStateReady, "type": "MAILCHIMP"})
	both := insertVersion43Connection(t, database, bson.M{"status": model.UserConnectionStateReconnect, "stateId": model.UserConnectionStateReady})
	renamed := insertVersion43Connection(t, database, bson.M{"stateId": model.UserConnectionStateReady})
	missing := insertVersion43Connection(t, database, bson.M{"type": "MAILCHIMP"})

	for range 2 {

		require.NoError(t, Version43(ctx, database))

		readyRow := loadVersion43Connection(t, database, ready)
		require.Equal(t, model.UserConnectionStateReady, readyRow["stateId"])
		require.NotContains(t, readyRow, "status")
		require.Equal(t, "MAILCHIMP", readyRow["type"], "the rest of the row is left alone")

		require.Equal(t, model.UserConnectionStateReconnect, loadVersion43Connection(t, database, both)["stateId"], "the old key is the newer value")
		require.Equal(t, model.UserConnectionStateReady, loadVersion43Connection(t, database, renamed)["stateId"])
		require.Equal(t, model.UserConnectionStatePending, loadVersion43Connection(t, database, missing)["stateId"])
	}
}
