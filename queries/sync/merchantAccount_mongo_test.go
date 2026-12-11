package sync

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// insertTestMerchantAccount writes one raw MerchantAccount, and returns the insert's error
func insertTestMerchantAccount(database *mongo.Database, userID primitive.ObjectID, stateID string, deleteDate int64) error {

	_, err := database.Collection("MerchantAccount").InsertOne(context.Background(), bson.M{
		"_id":        primitive.NewObjectID(),
		"userId":     userID,
		"type":       model.ConnectionProviderStripeConnect,
		"stateId":    stateID,
		"deleteDate": deleteDate,
	})

	return err
}

// TestMerchantAccountIndex_OnePending verifies that a User may hold one unfinished account per provider,
// beside any number of finished or deleted ones
func TestMerchantAccountIndex_OnePending(t *testing.T) {

	database := newResponseTestDatabase(t)
	ctx := context.Background()

	// Accounts saved before states existed carry none, and the index builds over them
	userID := primitive.NewObjectID()
	require.NoError(t, insertTestMerchantAccount(database, userID, "", 0))
	require.NoError(t, insertTestMerchantAccount(database, userID, "", 0))

	require.NoError(t, MerchantAccount(ctx, database))

	indexed, err := indexExists(ctx, database.Collection("MerchantAccount"), merchantAccountOnePendingIndex)
	require.NoError(t, err)
	require.True(t, indexed)

	// One PENDING account is allowed, and a second is refused
	require.NoError(t, insertTestMerchantAccount(database, userID, model.MerchantAccountStatePending, 0))
	require.True(t, mongo.IsDuplicateKeyError(insertTestMerchantAccount(database, userID, model.MerchantAccountStatePending, 0)))

	// Finished and deleted accounts are not counted
	require.NoError(t, insertTestMerchantAccount(database, userID, model.MerchantAccountStateReady, 0))
	require.NoError(t, insertTestMerchantAccount(database, userID, model.MerchantAccountStateReady, 0))
	require.NoError(t, insertTestMerchantAccount(database, userID, model.MerchantAccountStatePending, 1796000000))

	// Another User has a slot of their own
	require.NoError(t, insertTestMerchantAccount(database, primitive.NewObjectID(), model.MerchantAccountStatePending, 0))
}
