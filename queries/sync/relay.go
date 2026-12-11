package sync

import (
	"context"

	"github.com/EmissarySocial/emissary/tools/indexer"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Relay synchronizes the MongoDB indexes for the Relay collection
func Relay(ctx context.Context, database *mongo.Database) error {

	log.Trace().Str("database", database.Name()).Str("collection", "Relay").Msg("COLLECTION:")

	return indexer.Sync(ctx, database.Collection("Relay"), indexer.IndexSet{

		// idx_Relay_Recycle serves the nightly RecycleDomain purge (deleteDate > 0).
		"idx_Relay_Recycle": recycleIndex(),

		// Enforces one live Relay per inbox, across every server.  Soft-deleted rows are excluded,
		// so a relay can be added again after it is removed.  The collection is new with this index,
		// so there are no legacy duplicates to clear first.
		"idx_Relay_InboxURL_Unique": mongo.IndexModel{
			Keys: bson.D{
				{Key: "inboxUrl", Value: 1},
			},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.M{
				"deleteDate": 0,
			}),
		},

		// Finds the Relay that a relay's Accept or Reject answers
		"idx_Relay_FollowActivityID": mongo.IndexModel{
			Keys: bson.D{
				{Key: "followActivityId", Value: 1},
			},
		},
	})
}
