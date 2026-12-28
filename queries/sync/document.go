package sync

import (
	"context"

	"github.com/EmissarySocial/emissary/tools/indexer"
	"github.com/benpate/derp"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// documentLegacyIndex is the unique index that idx_Document_URLs_Actor replaced. While it exists,
// the collection still has rows written before every row had an actorId.
const documentLegacyIndex = "idx_Document_URLs"

// Document synchronizes the Document collection in the SHARED DATABASE, first giving a zero
// actorId to rows stored before the field was required.
func Document(ctx context.Context, database *mongo.Database) error {

	const location = "queries.sync.Document"

	log.Trace().Str("database", database.Name()).Str("collection", "Document").Msg("COLLECTION:")

	collection := database.Collection("Document")

	// RULE: The index sync waits for the backfill, because it drops the index that says one is still owed
	if err := backfillDocumentActors(ctx, collection); err != nil {
		return derp.Wrap(err, location, "Adding actorId to cached documents", database.Name())
	}

	return indexer.Sync(ctx, collection, indexer.IndexSet{

		"idx_Document_Metadata": mongo.IndexModel{
			Keys: bson.D{
				{Key: "metadata.relationType", Value: 1},
				{Key: "metadata.relationHref", Value: 1},
				{Key: "published", Value: 1},
			},
		},

		// idx_Document_Context serves QueryByContext (service.ActivityStream.QueryByContext),
		// which opens a conversation thread: object.context == X AND published > afterDate,
		// sorted by published. The equality-then-range-then-sort key order lets MongoDB bound
		// and order from the index, so thread reads scale with the thread -- not with the total
		// size of the shared Document cache.
		"idx_Document_Context": mongo.IndexModel{
			Keys: bson.D{
				{Key: "object.context", Value: 1},
				{Key: "published", Value: 1},
			},
		},

		// idx_Document_Expires serves the daily PurgeActivityStreamCache DeleteMany, which
		// removes documents whose "expires" epoch is older than the cutoff. Without it, the
		// purge is a full scan of the shared Document collection.
		"idx_Document_Expires": mongo.IndexModel{
			Keys: bson.D{
				{Key: "expires", Value: 1},
			},
		},

		"idx_Document_ActorFullText": mongo.IndexModel{
			Keys: bson.D{
				{Key: "_fts", Value: "text"},
				{Key: "_ftsx", Value: 1},
			},
			Options: options.Index().SetWeights(bson.M{
				"object.name":              1,
				"object.preferredUsername": 1,
				"object.summary":           1,
				"urls":                     1,
			}).SetPartialFilterExpression(bson.M{
				"metadata.documentCategory": "Actor",
			}),
		},

		// idx_Document_Actor serves the Mastodon people search (service.ActivityStream.SearchActors).
		// Only actors have a preferredUsername, so posts are left out of it.
		"idx_Document_Actor": mongo.IndexModel{
			Keys: bson.D{
				{Key: "object.preferredUsername", Value: 1},
			},
			Options: options.Index().SetPartialFilterExpression(bson.M{
				"object.preferredUsername": bson.M{"$exists": true},
			}),
		},

		// idx_Document_URLs_Actor serves every load by URL, and allows one copy of a URL for everyone
		// (a zero actorId) plus one private copy for each local actor. It replaces idx_Document_URLs.
		"idx_Document_URLs_Actor": mongo.IndexModel{
			Keys: bson.D{
				{Key: "urls", Value: 1},
				{Key: "actorId", Value: 1},
			},
			Options: options.Index().SetUnique(true),
		},
	})
}

// backfillDocumentActors gives a zero actorId, which means "stored for everyone", to each row that
// has none. It scans the collection, so it runs only while the legacy index is still present.
func backfillDocumentActors(ctx context.Context, collection *mongo.Collection) error {

	const location = "queries.sync.backfillDocumentActors"

	isOwed, err := indexExists(ctx, collection, documentLegacyIndex)

	if err != nil {
		return derp.Wrap(err, location, "Looking for the legacy index")
	}

	if !isOwed {
		return nil
	}

	filter := bson.M{"actorId": bson.M{"$exists": false}}
	update := bson.M{"$set": bson.M{"actorId": primitive.NilObjectID}}

	if _, err := collection.UpdateMany(ctx, filter, update); err != nil {
		return derp.Wrap(err, location, "Updating cached documents")
	}

	return nil
}
