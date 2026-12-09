package queries

import (
	"context"

	"github.com/benpate/data"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// NewsItemsMoveFolder refiles every live NewsItem in one of a User's Folders into another
func NewsItemsMoveFolder(ctx context.Context, collection data.Collection, userID primitive.ObjectID, fromFolderID primitive.ObjectID, toFolderID primitive.ObjectID, updateDate int64) error {

	criteria := exp.Equal("userId", userID).
		AndEqual("folderId", fromFolderID).
		AndEqual("deleteDate", 0)

	update := bson.M{"$set": bson.M{
		"folderId":   toFolderID,
		"updateDate": updateDate,
	}}

	return RawUpdate(ctx, collection, criteria, update)
}
