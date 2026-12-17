package indexer

import (
	"context"
	"fmt"
	"iter"
	"maps"
	"reflect"

	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// rangeFunc adapts a MongoDB cursor into an iterator that decodes each document into T
func rangeFunc[T any](ctx context.Context, cursor *mongo.Cursor) iter.Seq[T] {

	const location = "tools.indexer.rangeFunc"

	return func(yield func(value T) bool) {

		for cursor.Next(ctx) {

			select {
			case <-ctx.Done():
				return

			default:

				var value T
				if err := cursor.Decode(&value); err != nil {
					derp.Report(derp.Wrap(err, location, "Decoding record"))
					continue
				}

				if !yield(value) {
					return
				}
			}
		}
	}
}

// compareModel returns TRUE if the index and model are identical
func compareModel(currentIndex mapof.Any, newIndex mongo.IndexModel) bool {

	if newIndexMap := convertModelToMap(newIndex); reflect.DeepEqual(narrowCollation(currentIndex, newIndexMap), newIndexMap) {
		return true
	}

	log.Trace().Msg("indexes do not match")
	return false
}

// sameKeyOrder returns TRUE if the live index lists its keys in the declared order. Order matters to a
// compound index, and a declaration without an order (a bson.M) cannot disagree with it.
func sameKeyOrder(currentIndex bson.Raw, newIndex mongo.IndexModel) bool {

	declared, isOrdered := newIndex.Keys.(bson.D)

	if !isOrdered {
		return true
	}

	keys, isDocument := currentIndex.Lookup("key").DocumentOK()

	if !isDocument {
		return false
	}

	elements, err := keys.Elements()

	if err != nil || len(elements) != len(declared) {
		return false
	}

	for index, element := range elements {
		if element.Key() != declared[index].Key {
			return false
		}
	}

	return true
}

// narrowCollation returns a copy of the live index whose collation holds only the keys that the
// declared index sets. The live index is returned unchanged when either side has no collation.
func narrowCollation(currentIndex mapof.Any, newIndexMap mapof.Any) mapof.Any {

	declared, isDeclared := newIndexMap["collation"].(mapof.Any)

	if !isDeclared {
		return currentIndex
	}

	live, isLive := currentIndex["collation"].(mapof.Any)

	if !isLive {
		return currentIndex
	}

	narrowed := mapof.NewAny()

	for key := range declared {
		if value, exists := live[key]; exists {
			narrowed[key] = value
		}
	}

	result := make(mapof.Any, len(currentIndex))
	maps.Copy(result, currentIndex)
	result["collation"] = narrowed

	return result
}

// convertModelToMap flattens a mongo.IndexModel into a map, so that it can be compared against a live index definition
func convertModelToMap(newIndex mongo.IndexModel) mapof.Any {

	result := mapof.NewAny()

	if keys := newIndex.Keys; keys != nil {
		result["key"] = primitiveToMap(keys)
	}

	if newIndex.Options == nil {
		log.Trace().Msg("convertModelToMap: No options provided for new index")
		return result
	}

	if name := newIndex.Options.Name; name != nil {
		result["name"] = *name
	}

	if unique := newIndex.Options.Unique; unique != nil {
		result["unique"] = *unique
	}

	if sparse := newIndex.Options.Sparse; sparse != nil {
		result["sparse"] = *sparse
	}

	// A TTL index reads back with this key, so it must be in the map too, or the index never matches
	if expireAfterSeconds := newIndex.Options.ExpireAfterSeconds; expireAfterSeconds != nil {
		result["expireAfterSeconds"] = *expireAfterSeconds
	}

	if version := newIndex.Options.Version; version != nil {
		result["v"] = int32(*version)
	} else {
		result["v"] = int32(2)
	}

	if sphereIndexVersion := newIndex.Options.SphereVersion; sphereIndexVersion != nil {
		result["2dsphereIndexVersion"] = int32(*sphereIndexVersion)
	}

	if weights := newIndex.Options.Weights; weights != nil {
		result["weights"] = primitiveToMap(weights)

		// Set the default text index version for full-text indexes
		if textVersion := newIndex.Options.TextVersion; textVersion != nil {
			result["textIndexVersion"] = int32(*textVersion)
		} else {
			result["textIndexVersion"] = int32(3)
		}

		// Set the default language override for full-text indexes
		if language := newIndex.Options.LanguageOverride; language != nil {
			result["language_override"] = *language
		} else {
			result["language_override"] = "language"
		}

		// Set the default language for full-text indexes
		if language := newIndex.Options.DefaultLanguage; language != nil {
			result["default_language"] = *language
		} else {
			result["default_language"] = "english"
		}
	}

	if partialFilter := newIndex.Options.PartialFilterExpression; partialFilter != nil {
		result["partialFilterExpression"] = primitiveToMap(partialFilter)
	}

	if collation := newIndex.Options.Collation; collation != nil {
		result["collation"] = collationToMap(collation)
	}

	return result
}

// collationToMap flattens the collation keys that a model sets, in the types MongoDB reports
// them back. A zero value is unset, because the driver sends only the keys that are not zero.
func collationToMap(collation *options.Collation) mapof.Any {

	result := mapof.NewAny()

	if collation.Locale != "" {
		result["locale"] = collation.Locale
	}

	if collation.CaseLevel {
		result["caseLevel"] = true
	}

	if collation.CaseFirst != "" {
		result["caseFirst"] = collation.CaseFirst
	}

	if collation.Strength != 0 {
		result["strength"] = int32(collation.Strength) // #nosec G115 -- collation strength is a developer-supplied level from 1 to 5
	}

	if collation.NumericOrdering {
		result["numericOrdering"] = true
	}

	if collation.Alternate != "" {
		result["alternate"] = collation.Alternate
	}

	if collation.MaxVariable != "" {
		result["maxVariable"] = collation.MaxVariable
	}

	if collation.Normalization {
		result["normalization"] = true
	}

	if collation.Backwards {
		result["backwards"] = true
	}

	return result
}

// primitiveToMap converts a bson.E, bson.D, or bson.M into a mapof.Any
func primitiveToMap(input any) mapof.Any {

	result := mapof.NewAny()

	// Convert bson.E into mapof.Any
	if primitiveE, isPrimitiveE := input.(bson.E); isPrimitiveE {
		result[primitiveE.Key] = convertMapValue(primitiveE.Value)
		return result
	}

	// Convert bson.D into a mapof.Any
	if primitiveD, isPrimitiveD := input.(bson.D); isPrimitiveD {

		for _, primitiveE := range primitiveD {
			result[primitiveE.Key] = convertMapValue(primitiveE.Value)
		}

		return result
	}

	// Convert bson.M into a mapof.Any
	if primitiveM, isPrimitiveM := input.(bson.M); isPrimitiveM {

		for key, value := range primitiveM {
			result[key] = convertMapValue(value)
		}

		return result
	}

	log.Debug().Msg("primitiveToMap: Unrecognized input.. returning empty map.")
	return result
}

// convertMapValue normalizes a BSON value into the type that MongoDB reports back when the index is read
func convertMapValue(value any) any {

	switch typedValue := value.(type) {

	case nil:
		return nil
	case int:
		return int32(typedValue) // #nosec G115 -- index specs are developer-supplied direction/flag values (1, -1), never attacker-controlled
	case string:
		return typedValue
	case bool:
		return typedValue
	case bson.M:
		return primitiveToMap(typedValue)
	case bson.D:
		// A nested bson.D (e.g. a partial-filter operator written as bson.D{{"$exists", true}})
		// must normalize to the same map Mongo returns when it reads the index back, or
		// compareModel reports a permanent mismatch and Sync drops and rebuilds the index on
		// every boot.  Prefer bson.M at call sites; this keeps bson.D from silently churning.
		return primitiveToMap(typedValue)
	}

	// Fallback for other types
	log.Debug().Msg(fmt.Sprintf("Unrecognized type in primitive map: %T", value))

	return value
}
