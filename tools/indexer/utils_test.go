package indexer

import (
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
