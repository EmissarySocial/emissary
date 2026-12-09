package sync

import (
	"context"

	"github.com/EmissarySocial/emissary/tools/indexer"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Identity synchronizes the MongoDB indexes for the Identity collection
func Identity(ctx context.Context, database *mongo.Database) error {

	log.Trace().Str("database", database.Name()).Str("collection", "Identity").Msg("COLLECTION:")

	return indexer.Sync(ctx, database.Collection("Identity"), indexer.IndexSet{

		// idx_Identity_Recycle serves the nightly RecycleDomain purge (deleteDate > 0).
		"idx_Identity_Recycle": recycleIndex(),

		"idx_Identity_EmailAddress": mongo.IndexModel{
			Keys: bson.D{
				{Key: "emailAddress", Value: 1},
			},
			Options: options.Index().SetSparse(true),
		},

		// idx_Identity_EmailAddress_Folded serves the case-insensitive lookups by email address.
		// Its collation must match data-mongo's CaseSensitive(false), or no lookup can use it (BUG-006025)
		"idx_Identity_EmailAddress_Folded": mongo.IndexModel{
			Keys: bson.D{
				{Key: "emailAddress", Value: 1},
			},
			Options: options.Index().
				SetSparse(true).
				SetCollation(&options.Collation{
					Locale:   "en",
					Strength: 2,
				}),
		},

		"idx_Identity_WebfingerUsername": mongo.IndexModel{
			Keys: bson.D{
				{Key: "webfingerUsername", Value: 1},
			},
			Options: options.Index().SetSparse(true),
		},

		"idx_Identity_ActivityPubActor": mongo.IndexModel{
			Keys: bson.D{
				{Key: "activityPubActor", Value: 1},
			},
			Options: options.Index().SetSparse(true),
		},
	})
}
