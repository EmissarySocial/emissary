package sync

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// insertTestRelay writes one raw Relay document, bypassing the service layer and its duplicate check
func insertTestRelay(database *mongo.Database, inboxURL string, deleteDate int64) error {

	_, err := database.Collection("Relay").InsertOne(context.Background(), bson.M{
		"_id":        primitive.NewObjectID(),
		"inboxUrl":   inboxURL,
		"stateId":    "OFF",
		"deleteDate": deleteDate,
	})

	return err
}

// TestRelay_OneLiveRecordPerInbox confirms that the index, not just the service, refuses a second live copy of a relay
func TestRelay_OneLiveRecordPerInbox(t *testing.T) {

	database := newResponseTestDatabase(t)
	require.NoError(t, Relay(context.Background(), database))

	require.NoError(t, insertTestRelay(database, "https://relay.example/inbox", 0))

	// A second live copy is refused, which is what stops two servers adding one relay at once
	err := insertTestRelay(database, "https://relay.example/inbox", 0)
	require.True(t, mongo.IsDuplicateKeyError(err), "expected a duplicate key error, got %v", err)

	// Deleted copies do not count, so a relay can be added again after it is removed
	require.NoError(t, insertTestRelay(database, "https://relay.example/inbox", 1700000000))
	require.NoError(t, insertTestRelay(database, "https://relay.example/inbox", 1700000001))

	// Every index the service relies on exists
	names := make([]string, 0)
	cursor, err := database.Collection("Relay").Indexes().List(context.Background())
	require.NoError(t, err)

	for cursor.Next(context.Background()) {
		names = append(names, cursor.Current.Lookup("name").StringValue())
	}

	require.ElementsMatch(t, []string{"_id_", "idx_Relay_Recycle", "idx_Relay_InboxURL_Unique", "idx_Relay_FollowActivityID"}, names)
}
