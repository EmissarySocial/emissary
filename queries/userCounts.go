package queries

import (
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ClaimUserCounts makes the caller's transaction the only one that can write a User's counts, and
// returns FALSE when no live User matches.  The caller must then store all three counts.
func ClaimUserCounts(userCollection data.Collection, userID primitive.ObjectID) (bool, error) {

	const location = "queries.ClaimUserCounts"

	// Guarantee that we're using MongoDB
	collection := mongoCollection(userCollection)

	if collection == nil {
		return false, derp.Internal(location, "Collection must be a MongoDB collection")
	}

	// RULE: This must change the User, because MongoDB skips a write that changes nothing, and two
	// recounts would then not conflict.  The counts that follow replace the value.
	filter := bson.M{"_id": userID, "deleteDate": 0}
	update := bson.M{"$inc": bson.M{"followerCount": 1}}

	result, err := collection.UpdateOne(userCollection.Context(), filter, update)

	if err != nil {
		return false, derp.Wrap(err, location, "Claiming User", userID)
	}

	// A missing result claims nothing
	if result == nil {
		return false, nil
	}

	// Finders keepers
	return result.MatchedCount == 1, nil
}
