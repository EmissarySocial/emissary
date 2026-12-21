package indexer

import (
	"context"
	"slices"

	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Sync makes the indexes on a MongoDB collection match the provided set, dropping the ones that are no longer used
func Sync(ctx context.Context, collection *mongo.Collection, newIndexes map[string]mongo.IndexModel) error {

	const location = "tools.indexer.Sync"

	// Prepare the index set
	for key, newIndex := range newIndexes {

		if newIndex.Options == nil {
			newIndex.Options = options.Index()
		}

		newIndex.Options.SetName(key)
		newIndexes[key] = newIndex
	}

	// Get all indexes in the collection
	cursor, err := collection.Indexes().List(ctx)

	if err != nil {
		return err
	}

	database := collection.Database().Name()

	// Old definitions of the indexes being rebuilt, to put back if a rebuild fails
	previous := make(map[string]bson.Raw)

	// Scan all existing indexes to Delete any that are no longer used
	for rawIndex := range rangeFunc[bson.Raw](ctx, cursor) {

		// The map serves the field comparison; the raw document keeps the key order a map loses
		currentIndex := mapof.NewAny()

		if err := bson.Unmarshal(rawIndex, &currentIndex); err != nil {
			derp.Report(derp.Wrap(err, location, "Decoding index"))
			continue
		}

		name := currentIndex.GetString("name")

		// Skip the default _id_ index, as it cannot be removed or modified
		if name == "_id_" {
			continue
		}

		// See if the indexes match.  If so, then there's nothing to delete
		if newIndex, exists := newIndexes[name]; exists {

			if compareModel(currentIndex, newIndex) && sameKeyOrder(rawIndex, newIndex) {
				log.Trace().Str("database", database).Str("index", name).Msg("index in sync.")
				delete(newIndexes, name)
				continue
			}
		}

		// Fall through means that the index has been changed or deleted.  Drop the old index
		if _, err := collection.Indexes().DropOne(ctx, name); err != nil {

			// RULE: An index that could not be dropped keeps its old definition, so it is not rebuilt
			delete(newIndexes, name)
			derp.Report(derp.Wrap(err, location, "Dropping index", "index", name))
			continue
		}

		// Remember a changed index's old definition, in case the new one cannot be built
		if _, exists := newIndexes[name]; exists {
			previous[name] = slices.Clone(rawIndex)
		}
	}

	// Add new indexes that are not already in the collection
	for indexName, newIndex := range newIndexes {
		log.Trace().Str("database", database).Str("index", indexName).Msg("Creating added/changed index...")
		if bsonRaw, err := collection.Indexes().CreateOne(ctx, newIndex); err != nil {
			derp.Report(derp.Wrap(err, location, "Creating index", "index", indexName, newIndex, bsonRaw))

			// RULE: A changed index that cannot be rebuilt goes back to its old definition, so the
			// collection is never left without it
			if oldIndex, exists := previous[indexName]; exists {
				if err := restoreIndex(ctx, collection, oldIndex); err != nil {
					derp.Report(derp.Wrap(err, location, "Restoring index", "index", indexName))
				}
			}
		}
	}

	// RULE: An index that cannot be built is reported, not returned, so the rest still start
	return nil
}

// restoreIndex creates an index again from the definition that listIndexes reported for it
func restoreIndex(ctx context.Context, collection *mongo.Collection, definition bson.Raw) error {

	// listIndexes reports "ns" on older servers, which createIndexes does not accept
	index := bson.D{}

	if err := bson.Unmarshal(definition, &index); err != nil {
		return err
	}

	index = slices.DeleteFunc(index, func(element bson.E) bool { return element.Key == "ns" })

	command := bson.D{
		{Key: "createIndexes", Value: collection.Name()},
		{Key: "indexes", Value: bson.A{index}},
	}

	return collection.Database().RunCommand(ctx, command).Err()
}
