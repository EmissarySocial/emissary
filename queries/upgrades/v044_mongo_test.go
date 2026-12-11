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

// insertVersion44Account stores one raw MerchantAccount with the provided properties
func insertVersion44Account(t *testing.T, database *mongo.Database, record bson.M) primitive.ObjectID {

	t.Helper()

	merchantAccountID := primitive.NewObjectID()
	record["_id"] = merchantAccountID

	_, err := database.Collection("MerchantAccount").InsertOne(context.Background(), record)
	require.NoError(t, err)

	return merchantAccountID
}

// loadVersion44Account reads one MerchantAccount back as a plain map
func loadVersion44Account(t *testing.T, database *mongo.Database, merchantAccountID primitive.ObjectID) bson.M {

	t.Helper()

	result := bson.M{}
	err := database.Collection("MerchantAccount").FindOne(context.Background(), bson.M{"_id": merchantAccountID}).Decode(&result)
	require.NoError(t, err)

	return result
}

// TestVersion44 confirms that a Stripe Connect account with no state becomes READY, that a state
// already written is kept, that other providers are left alone, and that a second run changes nothing
func TestVersion44(t *testing.T) {

	database := newUpgradeTestDatabase(t)
	ctx := context.Background()

	missing := insertVersion44Account(t, database, bson.M{"type": model.ConnectionProviderStripeConnect, "name": "Stripe Connect"})
	empty := insertVersion44Account(t, database, bson.M{"type": model.ConnectionProviderStripeConnect, "stateId": ""})
	pending := insertVersion44Account(t, database, bson.M{"type": model.ConnectionProviderStripeConnect, "stateId": model.MerchantAccountStatePending})
	directStripe := insertVersion44Account(t, database, bson.M{"type": "STRIPE"})

	for range 2 {

		require.NoError(t, Version44(ctx, database))

		missingRow := loadVersion44Account(t, database, missing)
		require.Equal(t, model.MerchantAccountStateReady, missingRow["stateId"])
		require.Equal(t, "Stripe Connect", missingRow["name"], "the rest of the row is left alone")

		require.Equal(t, model.MerchantAccountStateReady, loadVersion44Account(t, database, empty)["stateId"])
		require.Equal(t, model.MerchantAccountStatePending, loadVersion44Account(t, database, pending)["stateId"], "a real PENDING record is never marked READY")
		require.NotContains(t, loadVersion44Account(t, database, directStripe), "stateId", "the dormant direct-Stripe provider is left alone")
	}
}
