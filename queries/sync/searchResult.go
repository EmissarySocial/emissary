package sync

import (
	"context"

	"github.com/EmissarySocial/emissary/tools/indexer"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// SearchResult synchronizes the MongoDB indexes for the SearchResult collection
func SearchResult(ctx context.Context, database *mongo.Database) error {

	log.Trace().Str("database", database.Name()).Str("collection", "SearchResult").Msg("COLLECTION:")

	return indexer.Sync(ctx, database.Collection("SearchResult"), searchResultIndexes())
}

// searchResultIndexes returns the index set for the SearchResult collection.
// It is separate from SearchResult so that tests can assert on the real keys.
func searchResultIndexes() indexer.IndexSet {

	return indexer.IndexSet{

		// idx_SearchResult_Recycle serves the nightly RecycleDomain purge (deleteDate > 0).
		"idx_SearchResult_Recycle": recycleIndex(),

		"idx_SearchResult_URL": mongo.IndexModel{
			Keys: bson.D{
				{Key: "url", Value: 1},
			},
			Options: options.Index().SetUnique(true),
		},

		// idx_SearchResult_ObjectID finds the records that describe one local User or Stream
		"idx_SearchResult_ObjectID": mongo.IndexModel{
			Keys: bson.D{
				{Key: "objectId", Value: 1},
			},
		},

		// idx_SearchResult_OwnerID finds the records of everything one local User owns
		"idx_SearchResult_OwnerID": mongo.IndexModel{
			Keys: bson.D{
				{Key: "ownerId", Value: 1},
			},
		},

		"idx_SearchResult_Notified": mongo.IndexModel{
			Keys: bson.D{
				{Key: "notifiedDate", Value: 1},
				{Key: "timeoutDate", Value: -1},
			},
		},

		"idx_SearchResult_Locked": mongo.IndexModel{
			Keys: bson.D{
				{Key: "lockId", Value: 1},
			},
		},

		"idx_SearchResult_Type_Tags": mongo.IndexModel{
			Keys: bson.D{
				{Key: "type", Value: 1},
				{Key: "tags", Value: 1},
				{Key: "shuffle", Value: 1},
			},
		},

		"idx_SearchResult_Type_Index": mongo.IndexModel{
			Keys: bson.D{
				{Key: "type", Value: 1},
				{Key: "index", Value: 1},
				{Key: "shuffle", Value: 1},
			},
		},

		"idx_SearchResult_Date": mongo.IndexModel{
			Keys: bson.D{
				{Key: "date", Value: 1},
			},
			Options: options.Index().SetPartialFilterExpression(bson.M{
				"date": bson.M{"$exists": true},
			}),
		},

		"idx_SearchResult_Shuffle": mongo.IndexModel{
			Keys: bson.D{
				{Key: "shuffle", Value: 1},
			},
		},

		"idx_SearchResult_Location": mongo.IndexModel{
			Keys: bson.D{
				{Key: "location", Value: "2dsphere"},
			},
			Options: options.Index().SetSphereVersion(3),
		},
	}
}
