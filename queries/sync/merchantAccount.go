package sync

import (
	"context"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/indexer"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// merchantAccountOnePendingIndex is the name of the index that allows one unfinished MerchantAccount per User and provider
const merchantAccountOnePendingIndex = "idx_MerchantAccount_OnePending"

// MerchantAccount synchronizes the MongoDB indexes for the MerchantAccount collection
func MerchantAccount(ctx context.Context, database *mongo.Database) error {

	log.Trace().Str("database", database.Name()).Str("collection", "MerchantAccount").Msg("COLLECTION:")

	return indexer.Sync(ctx, database.Collection("MerchantAccount"), indexer.IndexSet{

		// idx_MerchantAccount_Recycle serves the nightly RecycleDomain purge (deleteDate > 0).
		"idx_MerchantAccount_Recycle": recycleIndex(),

		"idx_MerchantAccount_User": mongo.IndexModel{
			Keys: bson.D{
				{Key: "userId", Value: 1},
				{Key: "_id", Value: 1},
			},
		},

		// idx_MerchantAccount_OnePending lets each User hold one unfinished account per provider, so two
		// servers that each start onboarding cannot both create one (BUG-006128).
		merchantAccountOnePendingIndex: mongo.IndexModel{
			Keys: bson.D{
				{Key: "userId", Value: 1},
				{Key: "type", Value: 1},
			},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.M{
				"stateId":    model.MerchantAccountStatePending,
				"deleteDate": 0,
			}),
		},
	})

}
