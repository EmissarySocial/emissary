package queries

import (
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ClaimSigninLockoutNotice stamps a User's lockout notice date with nowMillis, and returns FALSE when
// a notice was already claimed after cutoffMillis, so the database decides which server sends it.
func ClaimSigninLockoutNotice(session data.Session, userID primitive.ObjectID, nowMillis int64, cutoffMillis int64) (bool, error) {

	const location = "queries.ClaimSigninLockoutNotice"

	// Guarantee that we're using MongoDB
	collection := mongoCollection(session.Collection("User"))

	if collection == nil {
		return false, derp.Internal(location, "Collection must be a MongoDB collection")
	}

	// RULE: $not also matches a User whose record has never held the field
	filter := bson.M{
		"_id":                     userID,
		"deleteDate":              0,
		"signinLockoutNoticeDate": bson.M{"$not": bson.M{"$gte": cutoffMillis}},
	}

	// RULE: One field, never a whole-record save, which would overwrite an edit made meanwhile
	update := bson.M{"$set": bson.M{"signinLockoutNoticeDate": nowMillis}}

	result, err := collection.UpdateOne(session.Context(), filter, update)

	if err != nil {
		return false, derp.Wrap(err, location, "Claiming signin lockout notice", userID)
	}

	// A missing result claims nothing, so no notice is sent
	if result == nil {
		return false, nil
	}

	return result.MatchedCount == 1, nil
}
