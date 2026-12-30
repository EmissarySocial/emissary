package queries

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SetFollowersCount counts the number of Followers for a specific User and updates the User record.
func SetFollowersCount(userCollection data.Collection, followersCollection data.Collection, userID primitive.ObjectID) error {

	// The `type` clause matters: `parentId` is also used for Stream and Search followers, so
	// filtering on `parentId` alone is correct only by the accident that ObjectIDs do not collide
	// across collections.  Same shape as BUG-33.
	criteria := exp.Equal("parentId", userID).
		AndEqual("type", model.FollowerTypeUser).
		AndNotEqual("stateId", model.FollowerStateImportPending). // Imported, and not following yet
		AndEqual("deleteDate", 0)
	followerCount, err := followersCollection.Count(criteria)

	if err != nil {
		return derp.Wrap(err, "queries.SetFollowersCount", "Counting followers records")
	}

	// RULE: Write in the caller's session.  Outside it, this conflicts with a transaction that has
	// written the same User.
	return RawUpdate(userCollection.Context(), userCollection,
		exp.Equal("_id", userID),
		bson.M{
			"$set": bson.M{
				"followerCount": followerCount,
			},
		},
	)
}
