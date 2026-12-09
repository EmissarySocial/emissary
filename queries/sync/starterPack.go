package sync

import (
	"context"

	"github.com/EmissarySocial/emissary/tools/indexer"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// StarterPack synchronizes the MongoDB indexes for the StarterPack collection
func StarterPack(ctx context.Context, database *mongo.Database) error {

	log.Trace().Str("database", database.Name()).Str("collection", "StarterPack").Msg("COLLECTION:")

	return indexer.Sync(ctx, database.Collection("StarterPack"), indexer.IndexSet{

		// idx_StarterPack_Recycle serves the nightly RecycleDomain purge (deleteDate > 0).
		"idx_StarterPack_Recycle": recycleIndex(),

		// idx_StarterPack_Interests serves the onboarding page, which matches a new User's interests
		"idx_StarterPack_Interests": mongo.IndexModel{
			Keys: bson.D{
				{Key: "interestValues", Value: 1},
				{Key: "deleteDate", Value: 1},
				{Key: "rank", Value: 1},
			},
		},

		// idx_StarterPack_Rank serves the admin list
		"idx_StarterPack_Rank": mongo.IndexModel{
			Keys: bson.D{
				{Key: "deleteDate", Value: 1},
				{Key: "rank", Value: 1},
			},
		},
	})
}
