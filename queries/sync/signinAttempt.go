package sync

import (
	"context"

	"github.com/EmissarySocial/emissary/tools/indexer"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// SigninAttempt synchronizes the SigninAttempt collection in a Domain database.
func SigninAttempt(ctx context.Context, database *mongo.Database) error {

	log.Trace().Str("database", database.Name()).Str("collection", "SigninAttempt").Msg("COLLECTION:")

	return indexer.Sync(ctx, database.Collection("SigninAttempt"), indexer.IndexSet{

		// idx_SigninAttempt_Key serves the count, clear, and prune of an account's counter
		"idx_SigninAttempt_Key": mongo.IndexModel{
			Keys: bson.D{
				{Key: "key", Value: 1},
				{Key: "createDate", Value: -1},
			},
		},

		// idx_SigninAttempt_Key_Folded serves the count of a typed login, which ignores case.
		// Its collation must match data-mongo's CaseSensitive(false), or the count cannot use it
		"idx_SigninAttempt_Key_Folded": mongo.IndexModel{
			Keys: bson.D{
				{Key: "key", Value: 1},
				{Key: "createDate", Value: -1},
			},
			Options: options.Index().
				SetCollation(&options.Collation{
					Locale:   "en",
					Strength: 2,
				}),
		},

		// MongoDB deletes each attempt once its expiresAt passes, including counters nobody tries again
		"idx_SigninAttempt_Expires": mongo.IndexModel{
			Keys:    bson.D{{Key: "expiresAt", Value: 1}},
			Options: options.Index().SetExpireAfterSeconds(0),
		},
	})
}
