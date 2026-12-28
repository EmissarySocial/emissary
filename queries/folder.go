package queries

import (
	"context"

	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// FolderSetUnreadCount updates the "readDate" field on a folder, if the new value is greater than the existing value.
func FolderSetUnreadCount(collection data.Collection, userID primitive.ObjectID, folderID primitive.ObjectID, unreadCount int) error {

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

	// Execute the conditional update
	result := mongo.FindOneAndUpdate(context.Background(), filter, update)

	if err := result.Err(); err != nil {
		derp.Report(derp.Wrap(err, location, "Updating folder `unreadCount`", userID, folderID, unreadCount))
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
