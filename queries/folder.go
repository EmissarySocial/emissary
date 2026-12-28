package queries

import (
	"context"

	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// FolderSetUnreadCount sets the "unreadCount" field on one of a User's Folders, inside the caller's transaction (if any)
func FolderSetUnreadCount(ctx context.Context, collection data.Collection, userID primitive.ObjectID, folderID primitive.ObjectID, unreadCount int) error {

	const location = "queries.FolderSetUnreadCount"

	// Guarantee that we're using MongoDB
	mongo := mongoCollection(collection)

	if mongo == nil {
		return derp.Internal(location, "Database must be MongoDB")
	}

	// Create filter and update statements
	filter := bson.M{
		"_id":    folderID,
		"userId": userID,
	}

	update := bson.M{
		"$set": bson.M{
			"unreadCount": unreadCount,
		},
	}

	// A Folder that no longer exists matches nothing, which is not an error
	if _, err := mongo.UpdateOne(ctx, filter, update); err != nil {
		return derp.Wrap(err, location, "Updating folder `unreadCount`", userID, folderID)
	}

	// Woot.
	return nil
}

// FolderSetLoadingCount sets the number of Followings in a Folder that are loading their first posts
func FolderSetLoadingCount(session data.Session, userID primitive.ObjectID, folderID primitive.ObjectID, loadingCount int) error {

	const location = "queries.FolderSetLoadingCount"

	// Guarantee that we're using MongoDB
	collection := mongoCollection(session.Collection("Folder"))

	if collection == nil {
		return derp.Internal(location, "Collection must be a MongoDB collection")
	}

	// RULE: One field, never a whole-record save, which would overwrite an edit made meanwhile
	filter := bson.M{"_id": folderID, "userId": userID}
	update := bson.M{"$set": bson.M{"loadingCount": loadingCount}}

	if _, err := collection.UpdateOne(session.Context(), filter, update); err != nil {
		return derp.Wrap(err, location, "Updating folder `loadingCount`", userID, folderID)
	}

	// Count von Count approves
	return nil
}

// FolderClaim bumps the revision of one of a User's live Folders, and reports whether it matched.
// The bump always writes, so two transactions that claim the same Folder conflict.
func FolderClaim(ctx context.Context, collection data.Collection, userID primitive.ObjectID, folderID primitive.ObjectID) (bool, error) {

	const location = "queries.FolderClaim"

	// Guarantee that we're using MongoDB
	mongo := mongoCollection(collection)

	if mongo == nil {
		return false, derp.Internal(location, "Database must be MongoDB")
	}

	filter := bson.M{
		"_id":        folderID,
		"userId":     userID,
		"deleteDate": 0,
	}

	// RULE: One field, never a whole-record save, which would overwrite an edit made meanwhile
	update := bson.M{"$inc": bson.M{"signature": 1}}

	result, err := mongo.UpdateOne(ctx, filter, update)

	if err != nil {
		return false, derp.Wrap(err, location, "Claiming folder", userID, folderID)
	}

	if result == nil {
		return false, nil
	}

	return result.MatchedCount == 1, nil
}
