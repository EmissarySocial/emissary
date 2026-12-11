package sync

import (
	"context"
	"time"

	"github.com/EmissarySocial/emissary/tools/indexer"
	"github.com/benpate/derp"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// encryptionKeyParentIndex names the index that allows an actor one live EncryptionKey for each
// algorithm.  Its presence doubles as proof that the collection has already been de-duplicated.
const encryptionKeyParentIndex = "idx_EncryptionKey_OnePerAlgorithm"

// encryptionKeyLegacyAlgorithm is the algorithm of a key written before keys named theirs
const encryptionKeyLegacyAlgorithm = "RSA"

// EncryptionKey synchronizes the MongoDB indexes for the EncryptionKey collection
func EncryptionKey(ctx context.Context, database *mongo.Database) error {

	log.Trace().Str("database", database.Name()).Str("collection", "EncryptionKey").Msg("COLLECTION:")

	return indexer.Sync(ctx, database.Collection("EncryptionKey"), indexer.IndexSet{

		// idx_EncryptionKey_Recycle serves the nightly RecycleDomain purge (deleteDate > 0).
		"idx_EncryptionKey_Recycle": recycleIndex(),

		"idx_EncryptionKey_Parent": mongo.IndexModel{
			Keys: bson.D{
				{Key: "parentId", Value: 1},
			},
		},

		// One live key per actor and algorithm, whichever server creates it.  Nothing here removes duplicates:
		// over duplicate rows this build fails and is reported, until DeduplicateEncryptionKeys runs.
		encryptionKeyParentIndex: mongo.IndexModel{
			Keys: bson.D{
				{Key: "parentType", Value: 1},
				{Key: "parentId", Value: 1},
				{Key: "algorithm", Value: 1},
			},
			Options: options.Index().
				SetUnique(true).
				SetPartialFilterExpression(bson.M{
					"deleteDate": 0,
				}),
		},
	})
}

// DeduplicateEncryptionKeys soft-deletes every live key that shares its actor and algorithm with
// an older one, then builds the unique index.  It returns the number of keys removed, and does nothing once the index exists.
func DeduplicateEncryptionKeys(ctx context.Context, database *mongo.Database) (int, error) {

	const location = "queries.sync.DeduplicateEncryptionKeys"

	collection := database.Collection("EncryptionKey")

	// The index only builds over a collection with no duplicates, so its presence proves that
	// there is nothing left to find
	indexed, err := indexExists(ctx, collection, encryptionKeyParentIndex)

	if err != nil {
		return 0, derp.Wrap(err, location, "Looking for the unique index", database.Name())
	}

	if indexed {
		return 0, nil
	}

	// Collect every actor that has more than one live key of one algorithm, oldest key first.
	// A key that names no algorithm was written before keys did, and is an RSA key.
	pipeline := []bson.M{
		{"$match": bson.M{"deleteDate": 0}},
		{"$sort": bson.M{"_id": 1}},
		{"$group": bson.M{
			"_id": bson.M{
				"parentType": "$parentType",
				"parentId":   "$parentId",
				"algorithm":  bson.M{"$ifNull": bson.A{"$algorithm", encryptionKeyLegacyAlgorithm}},
			},
			"keyIds": bson.M{"$push": "$_id"},
		}},
		{"$match": bson.M{"keyIds.1": bson.M{"$exists": true}}},
	}

	cursor, err := collection.Aggregate(ctx, pipeline)

	if err != nil {
		return 0, derp.Wrap(err, location, "Grouping EncryptionKeys by parent", database.Name())
	}

	groups := make([]struct {
		KeyIDs []primitive.ObjectID `bson:"keyIds"`
	}, 0)

	if err := cursor.All(ctx, &groups); err != nil {
		return 0, derp.Wrap(err, location, "Reading EncryptionKeys from cursor", database.Name())
	}

	// RULE: The oldest key stays, because it is the one other servers are most likely to hold
	duplicates := make([]primitive.ObjectID, 0)

	for _, group := range groups {
		duplicates = append(duplicates, group.KeyIDs[1:]...)
	}

	// Soft-delete the rest, so a key removed in error can be restored before the nightly purge
	if len(duplicates) > 0 {

		update := bson.M{"$set": bson.M{"deleteDate": time.Now().UnixMilli()}}

		if _, err := collection.UpdateMany(ctx, bson.M{"_id": bson.M{"$in": duplicates}}, update); err != nil {
			return 0, derp.Wrap(err, location, "Deleting duplicate EncryptionKeys", database.Name())
		}

		log.Info().Str("database", database.Name()).Int("count", len(duplicates)).Msg("Removed duplicate EncryptionKeys")
	}

	// Build the index now, and not at the next start
	if err := EncryptionKey(ctx, database); err != nil {
		return len(duplicates), derp.Wrap(err, location, "Syncing indexes", database.Name())
	}

	// RULE: The sync only reports a failed build.  Without the index nothing is finished, so ask.
	indexed, err = indexExists(ctx, collection, encryptionKeyParentIndex)

	if err != nil {
		return len(duplicates), derp.Wrap(err, location, "Confirming the unique index", database.Name())
	}

	if !indexed {
		return len(duplicates), derp.Internal(location, "Unique index did not build", database.Name())
	}

	return len(duplicates), nil
}
