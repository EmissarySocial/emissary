package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestParseTextFilter confirms which terms are filters, and which are searched for as words
func TestParseTextFilter(t *testing.T) {

	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		term     string
		negate   bool
		expected TextFilter
		isFilter bool
	}{
		{"has:media", false, TextFilter{Name: "has", Value: "media"}, true},
		{"HAS:Poll", true, TextFilter{Name: "has", Value: "poll", negate: true}, true},
		{"is:reply", false, TextFilter{Name: "is", Value: "reply"}, true},
		{"from:@Ann@Remote.Example", false, TextFilter{Name: "from", Value: "ann@remote.example"}, true},
		{"from:me", false, TextFilter{Name: "from", Value: "me"}, true},
		{"language:pt-BR", false, TextFilter{Name: "language", Value: "pt"}, true},
		{"before:2026-12-01", false, TextFilter{Name: "before", Value: "2026-12-01", date: day}, true},
		{"during:2026-12-01", false, TextFilter{Name: "during", Value: "2026-12-01", date: day}, true},
		{"has:spaceship", false, TextFilter{}, false},
		{"before:tomorrow", false, TextFilter{}, false},
		{"from:", false, TextFilter{}, false},
		{"from:@", false, TextFilter{}, false},
		{"recipe:soup", false, TextFilter{}, false},
		{"photo", false, TextFilter{}, false},
	}

	for _, test := range tests {
		t.Run(test.term, func(t *testing.T) {
			filter, isFilter := parseTextFilter(test.term, test.negate)
			require.Equal(t, test.isFilter, isFilter)

			if isFilter {
				require.Equal(t, test.expected, filter)
			}
		})
	}
}

// TestTextQuery_Fits confirms which posts each filter lets through
func TestTextQuery_Fits(t *testing.T) {

	post := PostFacts{
		Author:    "https://remote.example/ann",
		Date:      time.Date(2026, 12, 1, 23, 30, 0, 0, time.UTC),
		Language:  "en-GB",
		Media:     []string{"gifv"},
		Link:      true,
		Sensitive: true,
	}

	tests := []struct {
		query    string
		expected bool
	}{
		{"has:media", true},
		{"-has:media", false},
		{"has:video", true},
		{"has:image", false},
		{"-has:image", true},
		{"has:audio", false},
		{"has:poll", false},
		{"has:link", true},
		{"is:reply", false},
		{"-is:reply", true},
		{"is:sensitive", true},
		{"language:en", true},
		{"language:fr", false},
		{"during:2026-12-01", true},
		{"during:2026-12-02", false},
		{"before:2026-12-01", false},
		{"before:2026-12-02", true},
		{"after:2026-11-30", true},
		{"after:2026-12-01", false},
		{"has:media -is:reply language:en", true},
		{"has:media is:reply", false},
		{"from:ann", false}, // Nobody has been looked up yet
		{"-from:ann", true},
		{"photo", true}, // Words are checked elsewhere
	}

	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			require.Equal(t, test.expected, ParseTextQuery(test.query).Fits(post))
		})
	}

	// A from filter matches the profile it was looked up as
	query := ParseTextQuery("from:ann")
	query.Filters[0].Authors = []string{post.Author}
	require.True(t, query.Fits(post))
}

// TestParseTextQuery_Filters confirms that filters are kept apart from the words to look for
func TestParseTextQuery_Filters(t *testing.T) {

	query := ParseTextQuery(`soup has:media -is:reply "has:poll" has:spaceship`)

	require.Equal(t, "soup has:poll has:spaceship", query.Index)
	require.Equal(t, []string{"soup", "has:spaceship"}, query.words)
	require.Equal(t, []string{"has poll"}, query.phrases)
	require.Len(t, query.Filters, 2)
	require.True(t, query.HasText())

	// Filters alone are enough to search with
	query = ParseTextQuery("from:me")
	require.False(t, query.HasText())
	require.False(t, query.IsEmpty())
	require.True(t, query.IsFiltered())
}
