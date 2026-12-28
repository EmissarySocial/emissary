package upgrades

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestVersion50 confirms that old SearchResults and SearchQueries are indexed as new ones are, and that
// a second run changes nothing
func TestVersion50(t *testing.T) {

	ctx := context.Background()
	database := newUpgradeTestDatabase(t)

	// A SearchResult indexed before numbers and other scripts were
	resultID := primitive.NewObjectID()
	_, err := database.Collection("SearchResult").InsertOne(ctx, bson.M{
		"_id":   resultID,
		"url":   "https://example.com/1",
		"name":  "Untouched",
		"text":  "Red apple plans for 2026, привет",
		"tags":  bson.A{"fruit"},
		"index": bson.A{"APL", "FR", "FRT", "PLNS", "RT"},
	})
	require.NoError(t, err)

	// A SearchQuery saved with both of its words in one sound, and one with only a tag
	insertQuery := func(query string, index sliceof.String, tags sliceof.String) primitive.ObjectID {
		record := model.NewSearchQuery()
		record.Query = query
		record.Index = index
		record.Tags = tags
		record.MakeSignature()
		_, err := database.Collection("SearchQuery").InsertOne(ctx, record)
		require.NoError(t, err)
		return record.SearchQueryID
	}

	queryID := insertQuery("red apple #fruit", sliceof.String{"RTPL"}, sliceof.String{"fruit"})
	tagID := insertQuery("#fruit", sliceof.String{}, sliceof.String{"fruit"})

	for range 2 {

		require.NoError(t, Version50(ctx, database))

		// The SearchResult has every word, and keeps its other fields
		result := model.NewSearchResult()
		require.NoError(t, database.Collection("SearchResult").FindOne(ctx, bson.M{"_id": resultID}).Decode(&result))
		require.Equal(t, sliceof.String{"=2026", "=привет", "APL", "FR", "FRT", "PLNS", "RT"}, result.Index)
		require.Equal(t, "Untouched", result.Name)

		// The SearchQuery now matches it, under the signature that a new follower would look for
		query := model.NewSearchQuery()
		require.NoError(t, database.Collection("SearchQuery").FindOne(ctx, bson.M{"_id": queryID}).Decode(&query))
		require.Equal(t, sliceof.String{"APL", "RT"}, query.Index)
		require.Equal(t, sliceof.String{"fruit"}, query.Tags)
		require.True(t, query.Match(&result))

		expected := model.NewSearchQuery()
		expected.SetQuery("red apple #fruit")
		expected.MakeSignature()
		require.Equal(t, expected.Signature, query.Signature)

		// The search for a tag is left alone
		tagQuery := model.NewSearchQuery()
		require.NoError(t, database.Collection("SearchQuery").FindOne(ctx, bson.M{"_id": tagID}).Decode(&tagQuery))
		require.Empty(t, tagQuery.Index)
		require.True(t, tagQuery.Match(&result))
	}
}
