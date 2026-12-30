package queries

import (
	"context"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SetFollowingCount recalculates a User's cached following count from the Following collection
func SetFollowingCount(userCollection data.Collection, followingCollection data.Collection, userID primitive.ObjectID) error {

	criteria := exp.Equal("userId", userID).AndEqual("deleteDate", 0)
	followingCount, err := followingCollection.Count(criteria)

	if err != nil {
		return derp.Wrap(err, "queries.SetFollowingCount", "Counting following records")
	}

	// RULE: Write in the caller's session.  Outside it, this conflicts with a transaction that has
	// written the same User.
	return RawUpdate(userCollection.Context(), userCollection,
		exp.Equal("_id", userID),
		bson.M{
			"$set": bson.M{
				"followingCount": followingCount,
			},
		},
	)
}

// ClaimStalledFollowing stamps a Following still LOADING from the load that began at `loadStarted`
// with a restart at `now`, and returns FALSE when that load has ended or was claimed elsewhere.
func ClaimStalledFollowing(session data.Session, followingID primitive.ObjectID, loadStarted int64, now int64) (bool, error) {

	const location = "queries.ClaimStalledFollowing"

	// Guarantee that we're using MongoDB
	collection := mongoCollection(session.Collection("Following"))

	if collection == nil {
		return false, derp.Internal(location, "Collection must be a MongoDB collection")
	}

	// RULE: The filter repeats every condition of a stall, so the database decides who restarts it.
	// A load stamps lastPolled when it begins, so the start time names one load.
	filter := bson.M{
		"_id":        followingID,
		"status":     model.FollowingStatusLoading,
		"lastPolled": loadStarted,
		"deleteDate": 0,
	}

	// The restart starts the stall clock again, and counts one more stall
	update := bson.M{
		"$set": bson.M{"lastPolled": now},
		"$inc": bson.M{"errorCount": 1},
	}

	result, err := collection.UpdateOne(session.Context(), filter, update)

	if err != nil {
		return false, derp.Wrap(err, location, "Claiming stalled Following", followingID)
	}

	// A missing result claims nothing, so nothing is restarted
	if result == nil {
		return false, nil
	}

	return result.MatchedCount == 1, nil
}

// FollowingsMoveFolder refiles every live Following in one of a User's Folders into another.
// It sends nothing, so each Following stays active.
func FollowingsMoveFolder(ctx context.Context, collection data.Collection, userID primitive.ObjectID, fromFolderID primitive.ObjectID, toFolderID primitive.ObjectID, toLabel string, updateDate int64) error {

	criteria := exp.Equal("userId", userID).
		AndEqual("folderId", fromFolderID).
		AndEqual("deleteDate", 0)

	update := bson.M{"$set": bson.M{
		"folderId":   toFolderID,
		"folder":     toLabel,
		"updateDate": updateDate,
	}}

	return RawUpdate(ctx, collection, criteria, update)
}
