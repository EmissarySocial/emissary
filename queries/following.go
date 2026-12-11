package queries

import (
	"context"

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

	return RawUpdate(context.Background(), userCollection,
		exp.Equal("_id", userID),
		bson.M{
			"$set": bson.M{
				"followingCount": followingCount,
			},
		},
	)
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
