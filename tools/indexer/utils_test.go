package indexer

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// TestCompareModel_TTLIndex confirms a TTL index matches the shape MongoDB reports for it, so Sync keeps it
func TestCompareModel_TTLIndex(t *testing.T) {

	declared := mongo.IndexModel{
		Keys:    bson.D{{Key: "expiresAt", Value: 1}},
		Options: options.Index().SetName("idx_Example_Expires").SetExpireAfterSeconds(0),
	}

	// What listIndexes returns for that index
	live := mapof.Any{
		"v":                  int32(2),
		"key":                mapof.Any{"expiresAt": int32(1)},
		"name":               "idx_Example_Expires",
		"expireAfterSeconds": int32(0),
	}

	require.True(t, compareModel(live, declared))

	// A different expiry is a different index, which Sync rebuilds
	live["expireAfterSeconds"] = int32(60)
	require.False(t, compareModel(live, declared))
}

// toolsIndexerRecord is the document type decoded by the rangeFunc tests
type toolsIndexerRecord struct {
	Name  string `bson:"name"`
	Count int    `bson:"count"`
}

// toolsIndexerCursor builds an in-memory cursor over the given documents
func toolsIndexerCursor(t *testing.T, documents ...any) *mongo.Cursor {
	t.Helper()

	cursor, err := mongo.NewCursorFromDocuments(documents, nil, nil)
	require.NoError(t, err)

	t.Cleanup(func() { _ = cursor.Close(context.Background()) })
	return cursor
}

// TestRangeFunc pins how a cursor is decoded, skipped, and abandoned
func TestRangeFunc(t *testing.T) {

	t.Run("every document is yielded in order", func(t *testing.T) {
		cursor := toolsIndexerCursor(t, bson.M{"name": "first", "count": 1}, bson.M{"name": "second", "count": 2})

		result := slices.Collect(rangeFunc[toolsIndexerRecord](context.Background(), cursor))

		require.Equal(t, []toolsIndexerRecord{{Name: "first", Count: 1}, {Name: "second", Count: 2}}, result)
	})

	t.Run("an empty cursor yields nothing", func(t *testing.T) {
		cursor := toolsIndexerCursor(t)

		result := slices.Collect(rangeFunc[toolsIndexerRecord](context.Background(), cursor))

		require.Empty(t, result)
	})

	t.Run("a document that cannot be decoded is skipped", func(t *testing.T) {
		cursor := toolsIndexerCursor(t,
			bson.M{"name": "first", "count": 1},
			bson.M{"name": "broken", "count": "not a number"},
			bson.M{"name": "third", "count": 3},
		)

		result := slices.Collect(rangeFunc[toolsIndexerRecord](context.Background(), cursor))

		require.Equal(t, []toolsIndexerRecord{{Name: "first", Count: 1}, {Name: "third", Count: 3}}, result)
	})

	t.Run("unknown fields are ignored and missing fields are zero", func(t *testing.T) {
		cursor := toolsIndexerCursor(t, bson.M{"other": true})

		result := slices.Collect(rangeFunc[toolsIndexerRecord](context.Background(), cursor))

		require.Equal(t, []toolsIndexerRecord{{}}, result)
	})

	t.Run("breaking out of the loop stops reading", func(t *testing.T) {
		cursor := toolsIndexerCursor(t, bson.M{"name": "first"}, bson.M{"name": "second"}, bson.M{"name": "third"})

		result := make([]string, 0)

		for record := range rangeFunc[toolsIndexerRecord](context.Background(), cursor) {
			result = append(result, record.Name)
			break
		}

		require.Equal(t, []string{"first"}, result)
		require.Equal(t, 2, cursor.RemainingBatchLength())
	})

	t.Run("a context canceled up front yields nothing", func(t *testing.T) {
		cursor := toolsIndexerCursor(t, bson.M{"name": "first"}, bson.M{"name": "second"})

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		result := slices.Collect(rangeFunc[toolsIndexerRecord](ctx, cursor))

		require.Empty(t, result)
	})

	t.Run("a context canceled mid-loop stops before the next document", func(t *testing.T) {
		cursor := toolsIndexerCursor(t, bson.M{"name": "first"}, bson.M{"name": "second"}, bson.M{"name": "third"})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		result := make([]string, 0)

		for record := range rangeFunc[toolsIndexerRecord](ctx, cursor) {
			result = append(result, record.Name)
			cancel()
		}

		require.Equal(t, []string{"first"}, result)
	})

	t.Run("a map target decodes any document", func(t *testing.T) {
		cursor := toolsIndexerCursor(t, bson.M{"name": "first", "count": int32(1)})

		result := slices.Collect(rangeFunc[mapof.Any](context.Background(), cursor))

		require.Equal(t, []mapof.Any{{"name": "first", "count": int32(1)}}, result)
	})
}

// TestCompareModel pins the match and mismatch cases beyond the TTL index
func TestCompareModel(t *testing.T) {

	declared := mongo.IndexModel{
		Keys:    bson.D{{Key: "userId", Value: 1}, {Key: "createDate", Value: -1}},
		Options: options.Index().SetName("idx_Example"),
	}

	live := func() mapof.Any {
		return mapof.Any{
			"v":    int32(2),
			"key":  mapof.Any{"userId": int32(1), "createDate": int32(-1)},
			"name": "idx_Example",
		}
	}

	t.Run("an identical index matches", func(t *testing.T) {
		require.True(t, compareModel(live(), declared))
	})

	t.Run("a different name does not match", func(t *testing.T) {
		current := live()
		current["name"] = "idx_Other"
		require.False(t, compareModel(current, declared))
	})

	t.Run("a different key direction does not match", func(t *testing.T) {
		current := live()
		current["key"] = mapof.Any{"userId": int32(1), "createDate": int32(1)}
		require.False(t, compareModel(current, declared))
	})

	t.Run("an extra live property does not match", func(t *testing.T) {
		current := live()
		current["background"] = true
		require.False(t, compareModel(current, declared))
	})

	t.Run("an int64 direction in the live index does not match", func(t *testing.T) {
		current := live()
		current["key"] = mapof.Any{"userId": int64(1), "createDate": int64(-1)}
		require.False(t, compareModel(current, declared))
	})

	t.Run("a plain map for the live key does not match a mapof.Any", func(t *testing.T) {
		current := live()
		current["key"] = map[string]any{"userId": int32(1), "createDate": int32(-1)}
		require.False(t, compareModel(current, declared))
	})

	t.Run("key order is not compared", func(t *testing.T) {
		reversed := mongo.IndexModel{
			Keys:    bson.D{{Key: "createDate", Value: -1}, {Key: "userId", Value: 1}},
			Options: options.Index().SetName("idx_Example"),
		}
		// Looks wrong: these are different compound indexes, but a map cannot tell them apart
		require.True(t, compareModel(live(), reversed))
	})

	t.Run("a nil live index matches nothing", func(t *testing.T) {
		require.False(t, compareModel(nil, declared))
	})

	t.Run("an empty live index matches the zero model", func(t *testing.T) {
		require.True(t, compareModel(mapof.Any{}, mongo.IndexModel{}))
	})
}

// TestConvertModelToMap pins every option that is copied into the comparison map
func TestConvertModelToMap(t *testing.T) {

	t.Run("the zero model is an empty map", func(t *testing.T) {
		require.Equal(t, mapof.Any{}, convertModelToMap(mongo.IndexModel{}))
	})

	t.Run("keys without options yield only the key", func(t *testing.T) {
		model := mongo.IndexModel{Keys: bson.D{{Key: "userId", Value: 1}}}
		require.Equal(t, mapof.Any{"key": mapof.Any{"userId": int32(1)}}, convertModelToMap(model))
	})

	t.Run("empty options yield only the default version", func(t *testing.T) {
		model := mongo.IndexModel{Options: options.Index()}
		require.Equal(t, mapof.Any{"v": int32(2)}, convertModelToMap(model))
	})

	t.Run("name, unique, sparse, and expiry are copied", func(t *testing.T) {
		model := mongo.IndexModel{
			Keys:    bson.D{{Key: "token", Value: 1}},
			Options: options.Index().SetName("idx_Token").SetUnique(true).SetSparse(false).SetExpireAfterSeconds(3600),
		}

		require.Equal(t, mapof.Any{
			"key":                mapof.Any{"token": int32(1)},
			"name":               "idx_Token",
			"unique":             true,
			"sparse":             false,
			"expireAfterSeconds": int32(3600),
			"v":                  int32(2),
		}, convertModelToMap(model))
	})

	t.Run("an explicit version replaces the default", func(t *testing.T) {
		model := mongo.IndexModel{Options: options.Index().SetVersion(1)}
		require.Equal(t, mapof.Any{"v": int32(1)}, convertModelToMap(model))
	})

	t.Run("a 2dsphere version is copied", func(t *testing.T) {
		model := mongo.IndexModel{
			Keys:    bson.D{{Key: "location", Value: "2dsphere"}},
			Options: options.Index().SetSphereVersion(3),
		}

		require.Equal(t, mapof.Any{
			"key":                  mapof.Any{"location": "2dsphere"},
			"v":                    int32(2),
			"2dsphereIndexVersion": int32(3),
		}, convertModelToMap(model))
	})

	t.Run("weights bring the full-text defaults", func(t *testing.T) {
		model := mongo.IndexModel{
			Keys:    bson.D{{Key: "text", Value: "text"}},
			Options: options.Index().SetWeights(bson.M{"title": 10, "body": 1}),
		}

		require.Equal(t, mapof.Any{
			"key":               mapof.Any{"text": "text"},
			"v":                 int32(2),
			"weights":           mapof.Any{"title": int32(10), "body": int32(1)},
			"textIndexVersion":  int32(3),
			"language_override": "language",
			"default_language":  "english",
		}, convertModelToMap(model))
	})

	t.Run("explicit full-text options replace the defaults", func(t *testing.T) {
		model := mongo.IndexModel{
			Options: options.Index().
				SetWeights(bson.D{{Key: "title", Value: 5}}).
				SetTextVersion(2).
				SetLanguageOverride("lang").
				SetDefaultLanguage("french"),
		}

		require.Equal(t, mapof.Any{
			"v":                 int32(2),
			"weights":           mapof.Any{"title": int32(5)},
			"textIndexVersion":  int32(2),
			"language_override": "lang",
			"default_language":  "french",
		}, convertModelToMap(model))
	})

	t.Run("full-text options without weights are dropped", func(t *testing.T) {
		model := mongo.IndexModel{
			Options: options.Index().SetTextVersion(2).SetLanguageOverride("lang").SetDefaultLanguage("french"),
		}

		require.Equal(t, mapof.Any{"v": int32(2)}, convertModelToMap(model))
	})

	t.Run("a partial filter is flattened, nested operators included", func(t *testing.T) {
		model := mongo.IndexModel{
			Options: options.Index().SetPartialFilterExpression(bson.M{
				"deleteDate": 0,
				"isOutbox":   true,
				"token":      bson.D{{Key: "$exists", Value: true}},
				"kind":       bson.M{"$gt": ""},
			}),
		}

		require.Equal(t, mapof.Any{
			"v": int32(2),
			"partialFilterExpression": mapof.Any{
				"deleteDate": int32(0),
				"isOutbox":   true,
				"token":      mapof.Any{"$exists": true},
				"kind":       mapof.Any{"$gt": ""},
			},
		}, convertModelToMap(model))
	})

	t.Run("options that are not compared are dropped", func(t *testing.T) {
		model := mongo.IndexModel{
			Options: options.Index().SetHidden(true).SetBits(26).SetMin(-180).SetMax(180).SetWildcardProjection(bson.M{"a": 1}),
		}

		require.Equal(t, mapof.Any{"v": int32(2)}, convertModelToMap(model))
	})
}

// TestPrimitiveToMap pins the three recognized BSON shapes and the empty fallback
func TestPrimitiveToMap(t *testing.T) {

	// check defines one conversion case
	check := func(name string, input any, want mapof.Any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, primitiveToMap(input))
		})
	}

	check("a bson.E becomes a one-key map", bson.E{Key: "userId", Value: 1}, mapof.Any{"userId": int32(1)})
	check("a zero bson.E has an empty key and an int32 zero", bson.E{Key: "", Value: 0}, mapof.Any{"": int32(0)})
	check("a bson.D becomes a map", bson.D{{Key: "a", Value: 1}, {Key: "b", Value: -1}}, mapof.Any{"a": int32(1), "b": int32(-1)})
	check("a duplicate key in a bson.D keeps the last value", bson.D{{Key: "a", Value: 1}, {Key: "a", Value: -1}}, mapof.Any{"a": int32(-1)})
	check("an empty bson.D is an empty map", bson.D{}, mapof.Any{})
	check("a nil bson.D is an empty map", bson.D(nil), mapof.Any{})
	check("a bson.M becomes a map", bson.M{"a": "text", "b": true}, mapof.Any{"a": "text", "b": true})
	check("a nil bson.M is an empty map", bson.M(nil), mapof.Any{})
	check("nested documents are converted at every depth", bson.M{"a": bson.D{{Key: "b", Value: bson.M{"c": 1}}}}, mapof.Any{"a": mapof.Any{"b": mapof.Any{"c": int32(1)}}})

	check("nil is an empty map", nil, mapof.Any{})
	check("a plain map is an empty map", map[string]any{"a": 1}, mapof.Any{})
	check("a mapof.Any is an empty map", mapof.Any{"a": 1}, mapof.Any{})
	check("a bson.A is an empty map", bson.A{bson.E{Key: "a", Value: 1}}, mapof.Any{})
	check("a pointer to a bson.D is an empty map", &bson.D{{Key: "a", Value: 1}}, mapof.Any{})
	check("a string is an empty map", "userId", mapof.Any{})
}

// TestConvertMapValue pins the normalized types and the pass-through fallback
func TestConvertMapValue(t *testing.T) {

	// check defines one conversion case
	check := func(name string, input any, want any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, convertMapValue(input))
		})
	}

	check("an int becomes an int32", 1, int32(1))
	check("a negative int becomes an int32", -1, int32(-1))
	check("zero becomes an int32", 0, int32(0))
	check("the largest int32 survives", math.MaxInt32, int32(math.MaxInt32))
	check("the smallest int32 survives", math.MinInt32, int32(math.MinInt32))
	check("an int past int32 wraps around", math.MaxInt32+1, int32(math.MinInt32))
	check("the largest int wraps to -1", math.MaxInt, int32(-1))
	check("a string is unchanged", "2dsphere", "2dsphere")
	check("an empty string is unchanged", "", "")
	check("a boolean is unchanged", true, true)
	check("a bson.M becomes a map", bson.M{"$gt": 0}, mapof.Any{"$gt": int32(0)})
	check("a bson.D becomes a map", bson.D{{Key: "$exists", Value: true}}, mapof.Any{"$exists": true})

	check("an int32 passes through", int32(7), int32(7))
	check("an int64 passes through as an int64", int64(7), int64(7))
	check("a float passes through", 1.5, 1.5)
	check("a bson.A passes through unconverted", bson.A{1, bson.M{"a": 1}}, bson.A{1, bson.M{"a": 1}})
	check("a bson.E passes through unconverted", bson.E{Key: "a", Value: 1}, bson.E{Key: "a", Value: 1})
	check("a plain map passes through unconverted", map[string]any{"a": 1}, map[string]any{"a": 1})
	check("a typed nil passes through", (*int)(nil), (*int)(nil))
}

// foldedIndex returns a unique index with the case-insensitive collation that data-mongo uses for CaseSensitive(false)
func foldedIndex() mongo.IndexModel {

	return mongo.IndexModel{
		Keys: bson.D{{Key: "username", Value: 1}},
		Options: options.Index().
			SetName("idx_Example_Folded").
			SetUnique(true).
			SetCollation(&options.Collation{Locale: "en", Strength: 2}),
	}
}

// liveFoldedIndex returns what listIndexes reports for foldedIndex, with every collation default filled in
func liveFoldedIndex() mapof.Any {

	return mapof.Any{
		"v":      int32(2),
		"key":    mapof.Any{"username": int32(1)},
		"name":   "idx_Example_Folded",
		"unique": true,
		"collation": mapof.Any{
			"locale":          "en",
			"caseLevel":       false,
			"caseFirst":       "off",
			"strength":        int32(2),
			"numericOrdering": false,
			"alternate":       "non-ignorable",
			"maxVariable":     "punct",
			"normalization":   false,
			"backwards":       false,
			"version":         "57.1",
		},
	}
}

// TestCompareModel_Collation confirms that a collated index matches the full collation MongoDB reports
// for it, so Sync keeps it, and that a changed, added, or removed collation is still a different index
func TestCompareModel_Collation(t *testing.T) {

	require.True(t, compareModel(liveFoldedIndex(), foldedIndex()))

	// The ICU version depends on the server release, and never decides a match
	live := liveFoldedIndex()
	live["collation"].(mapof.Any)["version"] = "153.14"
	require.True(t, compareModel(live, foldedIndex()))

	// A different strength is a different index
	live = liveFoldedIndex()
	live["collation"].(mapof.Any)["strength"] = int32(3)
	require.False(t, compareModel(live, foldedIndex()))

	// So is a different locale
	live = liveFoldedIndex()
	live["collation"].(mapof.Any)["locale"] = "fr"
	require.False(t, compareModel(live, foldedIndex()))

	// A collation the live index lacks is added
	live = liveFoldedIndex()
	delete(live, "collation")
	require.False(t, compareModel(live, foldedIndex()))

	// A collation the model no longer declares is removed
	plain := foldedIndex()
	plain.Options.Collation = nil
	require.False(t, compareModel(liveFoldedIndex(), plain))
}

// TestCompareModel_CollationLeavesLiveIndex confirms that comparing a collated index does not change the live index it reads
func TestCompareModel_CollationLeavesLiveIndex(t *testing.T) {

	live := liveFoldedIndex()

	require.True(t, compareModel(live, foldedIndex()))
	require.Equal(t, liveFoldedIndex(), live)
}

// TestNarrowCollation_UnreadableLiveCollation confirms that a live collation in an unexpected shape is left
// as it is, so the index reads as changed rather than as a match
func TestNarrowCollation_UnreadableLiveCollation(t *testing.T) {

	live := liveFoldedIndex()
	live["collation"] = bson.D{{Key: "locale", Value: "en"}, {Key: "strength", Value: int32(2)}}

	require.Equal(t, live, narrowCollation(live, convertModelToMap(foldedIndex())))
	require.False(t, compareModel(live, foldedIndex()))
}

// TestCollationToMap confirms that every collation key a model sets is flattened in the type MongoDB
// reports it back, and that a zero value is left out, as the driver leaves it out
func TestCollationToMap(t *testing.T) {

	require.Equal(t, mapof.Any{}, collationToMap(&options.Collation{}))

	require.Equal(t, mapof.Any{"locale": "en", "strength": int32(2)}, collationToMap(&options.Collation{Locale: "en", Strength: 2}))

	every := &options.Collation{
		Locale:          "fr",
		CaseLevel:       true,
		CaseFirst:       "upper",
		Strength:        3,
		NumericOrdering: true,
		Alternate:       "shifted",
		MaxVariable:     "space",
		Normalization:   true,
		Backwards:       true,
	}

	require.Equal(t, mapof.Any{
		"locale":          "fr",
		"caseLevel":       true,
		"caseFirst":       "upper",
		"strength":        int32(3),
		"numericOrdering": true,
		"alternate":       "shifted",
		"maxVariable":     "space",
		"normalization":   true,
		"backwards":       true,
	}, collationToMap(every))
}

// TestConvertMapValue_Nil keeps a nil key or filter value as nil, instead of panicking while logging its type
func TestConvertMapValue_Nil(t *testing.T) {

	require.NotPanics(t, func() {
		require.Nil(t, convertMapValue(nil))
	})

	// A partial filter that matches a missing field reaches convertMapValue through every shape
	require.NotPanics(t, func() {
		require.Equal(t, mapof.Any{"deleteDate": nil}, primitiveToMap(bson.M{"deleteDate": nil}))
		require.Equal(t, mapof.Any{"deleteDate": nil}, primitiveToMap(bson.D{{Key: "deleteDate", Value: nil}}))
		require.Equal(t, mapof.Any{"deleteDate": nil}, primitiveToMap(bson.E{Key: "deleteDate", Value: nil}))
	})

	// Types it does not recognize still pass through unchanged
	require.Equal(t, 1.5, convertMapValue(1.5))
}

// FuzzPrimitiveToMap builds BSON documents from fuzz input and checks the converted keys and types
func FuzzPrimitiveToMap(f *testing.F) {

	f.Add("userId", 1, "createDate", "text", true)
	f.Add("", 0, "", "", false)
	f.Add("a", math.MaxInt, "a", "2dsphere", true)
	f.Add("$exists", math.MinInt, "\xff", "日本語", false)

	f.Fuzz(func(t *testing.T, key1 string, number int, key2 string, text string, flag bool) {

		document := bson.D{
			{Key: key1, Value: number},
			{Key: key2, Value: bson.M{key1: text, key2 + "x": flag}},
		}

		result := primitiveToMap(document)

		// The last entry wins, so key2 always holds the nested map
		require.Equal(t, mapof.Any{key1: text, key2 + "x": flag}, result[key2])

		if key1 != key2 {
			require.Equal(t, int32(number), result[key1]) // #nosec G115 -- pins the wrap-around
			require.Len(t, result, 2)
		}

		// The model wrapper yields the same map under "key"
		require.Equal(t, mapof.Any{"key": result}, convertModelToMap(mongo.IndexModel{Keys: document}))
		require.True(t, compareModel(mapof.Any{"key": result}, mongo.IndexModel{Keys: document}))
	})
}
