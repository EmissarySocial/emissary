package sync

import (
	"context"

	"github.com/EmissarySocial/emissary/tools/indexer"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// SearchQuery synchronizes the MongoDB indexes for the SearchQuery collection
func SearchQuery(ctx context.Context, database *mongo.Database) error {

	log.Trace().Str("database", database.Name()).Str("collection", "SearchQuery").Msg("COLLECTION:")

	return indexer.Sync(ctx, database.Collection("SearchQuery"), searchQueryIndexes())
}

// searchQueryIndexes returns the index set for the SearchQuery collection.
// It is separate from SearchQuery so that tests can assert on the real keys.
func searchQueryIndexes() indexer.IndexSet {

	return indexer.IndexSet{

		// idx_SearchQuery_Recycle serves the nightly RecycleDomain purge (deleteDate > 0).
		"idx_SearchQuery_Recycle": recycleIndex(),

		"idx_SearchQuery_Signature": mongo.IndexModel{
			Keys: bson.D{
				{Key: "signature", Value: 1},
			},
		},
	}
}
