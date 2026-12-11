package sync

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/indexer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// bsonFieldNames returns the bson name of every field on a struct type, following inlined embeds.
// It mirrors the helper of the same shape in the model package, which cannot be imported here.
func bsonFieldNames(structType reflect.Type) []string {

	result := make([]string, 0, structType.NumField())

	for index := range structType.NumField() {

		field := structType.Field(index)
		name, options, _ := strings.Cut(field.Tag.Get("bson"), ",")

		// An inlined struct (journal.Journal, etc) contributes its fields to the parent document
		if strings.Contains(options, "inline") {
			if field.Type.Kind() == reflect.Struct {
				result = append(result, bsonFieldNames(field.Type)...)
			}
			continue
		}

		if name != "" && name != "-" {
			result = append(result, name)
		}
	}

	return result
}

// indexKeys returns every field name used by any index in the set, as a key or as a top-level
// field of a partial filter, deduplicated.
func indexKeys(indexes indexer.IndexSet) []string {

	seen := make(map[string]bool)
	result := make([]string, 0)

	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			result = append(result, name)
		}
	}

	for _, index := range indexes {

		if keys, ok := index.Keys.(bson.D); ok {
			for _, key := range keys {
				add(key.Key)
			}
		}

		for _, name := range partialFilterFields(index) {
			add(name)
		}
	}

	return result
}

// partialFilterFields returns the top-level field names of an index's partial filter, skipping operators.
func partialFilterFields(index mongo.IndexModel) []string {

	if index.Options == nil {
		return nil
	}

	result := make([]string, 0)

	switch filter := index.Options.PartialFilterExpression.(type) {

	case bson.M:
		for name := range filter {
			result = append(result, name)
		}

	case bson.D:
		for _, element := range filter {
			result = append(result, element.Key)
		}
	}

	return slices.DeleteFunc(result, func(name string) bool {
		return strings.HasPrefix(name, "$")
	})
}

// assertIndexKeysExist fails for each index key or partial-filter field that names no bson field of the model.
func assertIndexKeysExist(t *testing.T, indexes indexer.IndexSet, modelType reflect.Type) {

	known := bsonFieldNames(modelType)

	for _, key := range indexKeys(indexes) {

		// Only the FIRST segment has to be a known field: a dotted key may reach into a
		// sub-document, but its root must exist or the index indexes nothing.
		root, _, _ := strings.Cut(key, ".")
		assert.Contains(t, known, root, "index field %q names no bson field on %s", key, modelType)
	}
}

// TestSearchResultIndexKeysExist guards every index key on the SearchResult collection
// against the model it indexes.
//
// An index key is a plain string that no compiler checks. A key naming a field that does not
// exist builds an EMPTY index, silently: MongoDB reports no error, the query planner never uses
// it, and the queries it was meant to serve quietly fall back to a collection scan. That is what
// `place.location` did here from 2025-10-30 until BUG-139 -- the field has always been `location`,
// and `places` was a *Stream* field that Version20 renamed years earlier.
func TestSearchResultIndexKeysExist(t *testing.T) {
	assertIndexKeysExist(t, searchResultIndexes(), reflect.TypeOf(model.SearchResult{}))
}

// TestSearchResultLocationIsGeospatiallyIndexable pins the pairing that makes the 2dsphere index
// work: the key must name the field, and the field must marshal as GeoJSON. `$geoIntersects`
// accepts GeoJSON only, so a bare coordinate array on either side is a silent miss.
func TestSearchResultLocationIsGeospatiallyIndexable(t *testing.T) {

	require.Contains(t, indexKeys(searchResultIndexes()), "location")

	fields := bsonFieldNames(reflect.TypeOf(model.SearchResult{}))
	require.Contains(t, fields, "location", "the 2dsphere index key must name a real field")

	// The shape half of the contract is pinned by model.TestSearchResult_LocationStoredAsGeoJSON
	require.NotContains(t, fields, "place", "`place` has never been a SearchResult field -- see BUG-139")
}
