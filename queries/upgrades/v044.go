package upgrades

import (
	"context"
	"fmt"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// Version44 marks every Stripe Connect MerchantAccount saved before accounts had a state as READY
// (BUG-006128).  A row that already has a state is left alone, so it is safe to run more than once.
func Version44(ctx context.Context, session *mongo.Database) error {

	const location = "queries.upgrades.Version44"

	fmt.Println("... Version 44")

	// An empty string and a missing key are the same state; null matches both missing and null
	result, err := session.Collection("MerchantAccount").UpdateMany(
		ctx,
		bson.M{
			"type":    model.ConnectionProviderStripeConnect,
			"stateId": bson.M{"$in": bson.A{"", nil}},
		},
		bson.M{"$set": bson.M{"stateId": model.MerchantAccountStateReady}},
	)

	if err != nil {
		return derp.Wrap(err, location, "Marking Stripe Connect accounts READY")
	}

	fmt.Println("...... marked " + fmt.Sprint(modifiedCount(result)) + " merchant accounts READY")

	return nil
}
