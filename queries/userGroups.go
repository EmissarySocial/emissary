package queries

import (
	"context"

	"github.com/benpate/data"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// UsersRemoveGroup removes a Group from every User who belongs to it, deleted Users included
func UsersRemoveGroup(ctx context.Context, userCollection data.Collection, groupID primitive.ObjectID) error {

	criteria := exp.Equal("groupIds", groupID)
	update := bson.M{"$pull": bson.M{"groupIds": groupID}}

	return RawUpdate(ctx, userCollection, criteria, update)
}
