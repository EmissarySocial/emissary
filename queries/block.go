package queries

import (
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SetRuleCount recalculates a User's cached rule count from the Rule collection
func SetRuleCount(userCollection data.Collection, ruleCollection data.Collection, userID primitive.ObjectID) error {

	// Count the rules for this User
	criteria := exp.Equal("userId", userID).AndEqual("deleteDate", 0)
	rulesCount, err := ruleCollection.Count(criteria)

	if err != nil {
		return derp.Wrap(err, "queries.SetRulesCount", "Counting rules records")
	}

	// RULE: Write in the caller's session.  Outside it, this conflicts with a transaction that has
	// written the same User.
	return RawUpdate(userCollection.Context(), userCollection,
		exp.Equal("_id", userID),
		bson.M{
			"$set": bson.M{
				"ruleCount": rulesCount,
			},
		},
	)
}
