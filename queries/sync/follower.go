package sync

import (
	"context"

	"github.com/EmissarySocial/emissary/tools/indexer"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Follower synchronizes the MongoDB indexes for the Follower collection
func Follower(ctx context.Context, database *mongo.Database) error {

	log.Trace().Str("database", database.Name()).Str("collection", "Follower").Msg("COLLECTION:")

	return indexer.Sync(ctx, database.Collection("Follower"), indexer.IndexSet{

		// idx_Follower_Recycle serves the nightly RecycleDomain purge (deleteDate > 0).
		"idx_Follower_Recycle": recycleIndex(),

		"idx_Follower_Parent": mongo.IndexModel{
			Keys: bson.D{
				{Key: "type", Value: 1},
				{Key: "parentId", Value: 1},
				{Key: "method", Value: 1},
			},
		},

		// idx_Follower_Actor finds every Follower that a remote account holds, across all parents,
		// so an inbound Delete of that account is checked and removed without a scan.
		"idx_Follower_Actor": mongo.IndexModel{
			Keys: bson.D{
				{Key: "actor.profileUrl", Value: 1},
			},
			Options: options.Index().SetPartialFilterExpression(bson.M{"deleteDate": 0}),
		},
	})
}
