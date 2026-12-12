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

// jwtKeyNameIndex names the unique index on keyName.  Its presence proves
// that the collection has already been de-duplicated.
const jwtKeyNameIndex = "idx_JWT_KeyName_Unique"

// JWT synchronizes the MongoDB indexes for a JWT collection, in a domain's database or the
// common database, de-duplicating it first so that the unique index can build
func JWT(ctx context.Context, database *mongo.Database) error {

	const location = "queries.sync.JWT"

	log.Trace().Str("database", database.Name()).Str("collection", "JWT").Msg("COLLECTION:")

	collection := database.Collection("JWT")

	// A failed dedupe is reported but not returned: only the unique index fails to build,
	// and the next startup tries again.
	if err := deduplicateJWTKeys(ctx, collection); err != nil {
		derp.Report(derp.Wrap(err, location, "Removing duplicate JWT keys", database.Name()))
	}

	return indexer.Sync(ctx, collection, indexer.IndexSet{

		// Lets the database, not the servers, decide which key a name has (BUG-305)
		jwtKeyNameIndex: mongo.IndexModel{
			Keys: bson.D{
				{Key: "keyName", Value: 1},
			},
			Options: options.Index().SetUnique(true),
		},
	})
}

// jwtKeyGroup collects the IDs of every key stored under one name, oldest first
type jwtKeyGroup struct {
	JWTKeyIDs []primitive.ObjectID `bson:"jwtKeyIds"`
}

// deduplicateJWTKeys deletes every key but the oldest under each name, so that the unique index
// can build.  Once the index exists no duplicate can be written, so later startups skip the scan.
func deduplicateJWTKeys(ctx context.Context, collection *mongo.Collection) error {

	const location = "queries.sync.deduplicateJWTKeys"

	// The index is only ever created after a successful cleanup,
	// so its presence proves that there is nothing left to find.
	indexed, err := indexExists(ctx, collection, jwtKeyNameIndex)

	if err != nil {
		return derp.Wrap(err, location, "Looking for the unique index")
	}

	if indexed {
		return nil
	}

	// Collect every name that holds more than one key, oldest first
	pipeline := []bson.M{
		{"$sort": bson.M{"_id": 1}},
		{"$group": bson.M{
			"_id":       "$keyName",
			"jwtKeyIds": bson.M{"$push": "$_id"},
		}},
		{"$match": bson.M{"jwtKeyIds.1": bson.M{"$exists": true}}},
	}

	cursor, err := collection.Aggregate(ctx, pipeline, options.Aggregate().SetAllowDiskUse(true))

	if err != nil {
		return derp.Wrap(err, location, "Grouping JWT keys by name")
	}

	groups := make([]jwtKeyGroup, 0)

	if err := cursor.All(ctx, &groups); err != nil {
		return derp.Wrap(err, location, "Reading JWT keys from cursor")
	}

	// Everything after the oldest key in each group is displaced
	displaced := make([]primitive.ObjectID, 0)

	for _, group := range groups {

		// RULE: A group with one key displaces nothing
		if len(group.JWTKeyIDs) < 2 {
			continue
		}

		displaced = append(displaced, group.JWTKeyIDs[1:]...)
	}

	if len(displaced) == 0 {
		return nil
	}

	// Hard delete, because a key lookup does not filter on deleteDate
	if _, err := collection.DeleteMany(ctx, bson.M{"_id": bson.M{"$in": displaced}}); err != nil {
		return derp.Wrap(err, location, "Deleting duplicate JWT keys")
	}

	log.Info().
		Str("database", collection.Database().Name()).
		Int("count", len(displaced)).
		Msg("Removed duplicate JWT keys")

	// There can be only one.
	return nil
}
