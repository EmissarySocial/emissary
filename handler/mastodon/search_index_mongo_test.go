package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/build"
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestSearchIndex_NumbersAndScripts confirms that a saved SearchResult is found by its numbers and its
// non-Latin words, and by nothing that it does not say
func TestSearchIndex_NumbersAndScripts(t *testing.T) {

	factory, session, _ := newSearchTestFactory(t)

	// Save a post to the index
	searchResult := model.NewSearchResult()
	searchResult.Type = "Note"
	searchResult.URL = "https://localhost/soup"
	searchResult.Text = "Soup plans for 2026 привет"
	require.NoError(t, factory.SearchResult().Save(session, &searchResult, "test"))

	// Look for it the way that a website template does
	for query, want := range map[string]int{
		"soup":        1,
		"2026":        1,
		"привет":      1,
		"ПРИВЕТ soup": 1,
		"soup 2026":   1,
		"soup 2025":   0,
		"2025":        0,
		"пока":        0,
	} {
		search := build.NewSearchBuilder(factory.SearchTag(), factory.SearchResult(), factory.Rule(), primitive.NilObjectID, session, exp.All(), query)
		found, err := search.Slice()
		require.NoError(t, err)
		require.Len(t, found, want, "query %q", query)
	}
}
