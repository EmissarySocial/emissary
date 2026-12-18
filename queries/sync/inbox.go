package sync

import (
	"context"

	"github.com/EmissarySocial/emissary/tools/indexer"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Inbox synchronizes the MongoDB indexes for the Inbox collection
func Inbox(ctx context.Context, database *mongo.Database) error {

	log.Trace().Str("database", database.Name()).Str("collection", "Inbox").Msg("COLLECTION:")

	return indexer.Sync(ctx, database.Collection("Inbox"), indexer.IndexSet{

		"idx_Inbox_ActivityID": mongo.IndexModel{
			Keys: bson.D{
				{Key: "userId", Value: 1},
				{Key: "activityId", Value: 1},
			},
			Options: options.Index().SetUnique(true),
		},

		"idx_Inbox_DirectMessages": mongo.IndexModel{
			Keys: bson.D{
				{Key: "userId", Value: 1},
				{Key: "_id", Value: 1},
			},
			Options: options.Index().SetPartialFilterExpression(bson.M{"isPublic": false}),
		},

		// idx_Inbox_Direct serves the direct-message collection, which filters by userId and
		// isDirect and sorts by _id. It sits beside idx_Inbox_DirectMessages, which the MLS collection still uses.
		"idx_Inbox_Direct": mongo.IndexModel{
			Keys: bson.D{
				{Key: "userId", Value: 1},
				{Key: "_id", Value: 1},
			},
			Options: options.Index().SetPartialFilterExpression(bson.M{"isDirect": true}),
		},

		// idx_Inbox_Direct_Object finds the direct message that a reply, an edit, or a reaction names
		"idx_Inbox_Direct_Object": mongo.IndexModel{
			Keys: bson.D{
				{Key: "userId", Value: 1},
				{Key: "objectId", Value: 1},
			},
			Options: options.Index().SetPartialFilterExpression(bson.M{"isDirect": true}),
		},

		// idx_Inbox_User serves the general inbox listing (Inbox.RangeByUser), which filters by
		// userId and sorts by _id. The DirectMessages index above is partial on isPublic:false, so
		// it cannot serve an all-messages listing; without this non-partial index MongoDB blocking-
		// sorts the user's whole inbox on every page.
		"idx_Inbox_User": mongo.IndexModel{
			Keys: bson.D{
				{Key: "userId", Value: 1},
				{Key: "_id", Value: 1},
			},
		},
	})
}
