package upgrades

import (
	"context"
	"fmt"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// Version43 renames every UserConnection's `status` to `stateId`, and gives any connection left
// with no state the PENDING state.  It is safe to run more than once.
func Version43(ctx context.Context, session *mongo.Database) error {

	const location = "queries.upgrades.Version43"

	fmt.Println("... Version 43")

	collection := session.Collection("UserConnection")

	// RULE: a row that holds both keys was written by a server still running the old code, after
	// an earlier run of this slot, so its `status` is the newer value and replaces `stateId`
	renamed, err := collection.UpdateMany(
		ctx,
		bson.M{"status": bson.M{"$exists": true}},
		bson.M{"$rename": bson.M{"status": "stateId"}},
	)

	if err != nil {
		return derp.Wrap(err, location, "Renaming UserConnection status")
	}

	// An empty string and a missing key are the same state; null matches both missing and null
	defaulted, err := collection.UpdateMany(
		ctx,
		bson.M{"stateId": bson.M{"$in": bson.A{"", nil}}},
		bson.M{"$set": bson.M{"stateId": model.UserConnectionStatePending}},
	)

	if err != nil {
		return derp.Wrap(err, location, "Defaulting UserConnection stateId")
	}

	fmt.Println("...... renamed " + fmt.Sprint(modifiedCount(renamed)) + " connections, and marked " + fmt.Sprint(modifiedCount(defaulted)) + " PENDING")

	return nil
}

// modifiedCount returns the number of documents an update changed, or zero when it reports none
func modifiedCount(result *mongo.UpdateResult) int64 {

	if result == nil {
		return 0
	}

	return result.ModifiedCount
}
