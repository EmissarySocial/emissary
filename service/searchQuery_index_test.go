package service

import (
	"net/url"
	"slices"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/parse"
	"github.com/EmissarySocial/emissary/tools/sorted"
	"github.com/stretchr/testify/require"
)

// TestSearchQuery_MatchesIndex confirms that a saved search matches the posts that hold every one of its
// words, as the search index stores them
func TestSearchQuery_MatchesIndex(t *testing.T) {

	tests := []struct {
		name  string
		query string
		text  string
		match bool
	}{
		{"one word", "apple", "A red apple", true},
		{"two words", "red apple", "A red apple", true},
		{"two words in another order", "apple red", "A red apple", true},
		{"two words with a comma", "red, apple", "A red apple", true},
		{"one of two words", "red apple", "A green apple", false},
		{"a number", "2026", "Plans for 2026.", true},
		{"another number", "2025", "Plans for 2026.", false},
		{"a word and a number", "plans 2026", "Plans for 2026.", true},
		{"a word and another number", "plans 2025", "Plans for 2026.", false},
		{"zero is not a sound", "0", "The end", false},
		{"Cyrillic", "привет", "Привет, мир!", true},
		{"other Cyrillic", "пока", "Привет, мир!", false},
		{"Japanese", "雪", "雪 が ふる", true},
	}

	service := NewSearchQuery()

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {

			// Index the text the way that SearchResult.Save does
			searchResult := model.NewSearchResult()
			index := textIndex(parse.Split(test.text)...)
			slices.Sort(index)
			searchResult.Index = sorted.Unique(index)

			searchQuery, isPopulated := service.parseQueryValues(url.Values{"q": []string{test.query}})
			require.True(t, isPopulated)
			require.Equal(t, test.match, searchQuery.Match(&searchResult))
		})
	}
}

// TestSearchQuery_NoWords confirms that a search with nothing to look for is refused, and so never
// matches everything
func TestSearchQuery_NoWords(t *testing.T) {
	service := NewSearchQuery()
	_, isPopulated := service.parseQueryValues(url.Values{"q": []string{"&"}})
	require.False(t, isPopulated)
}
