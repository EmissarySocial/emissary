package mastodon

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestParseSearchFilter confirms which terms are filters, and which are searched for as words
func TestParseSearchFilter(t *testing.T) {

	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		term     string
		negate   bool
		expected searchFilter
		isFilter bool
	}{
		{"has:media", false, searchFilter{name: "has", value: "media"}, true},
		{"HAS:Poll", true, searchFilter{name: "has", value: "poll", negate: true}, true},
		{"is:reply", false, searchFilter{name: "is", value: "reply"}, true},
		{"from:@Ann@Remote.Example", false, searchFilter{name: "from", value: "ann@remote.example"}, true},
		{"from:me", false, searchFilter{name: "from", value: "me"}, true},
		{"language:pt-BR", false, searchFilter{name: "language", value: "pt"}, true},
		{"before:2026-12-01", false, searchFilter{name: "before", value: "2026-12-01", date: day}, true},
		{"during:2026-12-01", false, searchFilter{name: "during", value: "2026-12-01", date: day}, true},
		{"has:spaceship", false, searchFilter{}, false},
		{"before:tomorrow", false, searchFilter{}, false},
		{"from:", false, searchFilter{}, false},
		{"from:@", false, searchFilter{}, false},
		{"recipe:soup", false, searchFilter{}, false},
		{"photo", false, searchFilter{}, false},
	}

	for _, test := range tests {
		t.Run(test.term, func(t *testing.T) {
			filter, isFilter := parseSearchFilter(test.term, test.negate)
			require.Equal(t, test.isFilter, isFilter)

			if isFilter {
				require.Equal(t, test.expected, filter)
			}
		})
	}
}

// TestSearchQuery_Fits confirms which posts each filter lets through
func TestSearchQuery_Fits(t *testing.T) {

	post := postFacts{
		author:    "https://remote.example/ann",
		date:      time.Date(2026, 12, 1, 23, 30, 0, 0, time.UTC),
		language:  "en-GB",
		media:     []string{"gifv"},
		link:      true,
		sensitive: true,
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
			require.Equal(t, test.expected, parseSearchQuery(test.query).fits(post))
		})
	}

	// A from filter matches the profile it was looked up as
	query := parseSearchQuery("from:ann")
	query.filters[0].authors = []string{post.author}
	require.True(t, query.fits(post))
}

// TestParseSearchQuery_Filters confirms that filters are kept apart from the words to look for
func TestParseSearchQuery_Filters(t *testing.T) {

	query := parseSearchQuery(`soup has:media -is:reply "has:poll" has:spaceship`)

	require.Equal(t, "soup has:poll has:spaceship", query.index)
	require.Equal(t, []string{"soup", "has:spaceship"}, query.words)
	require.Equal(t, []string{"has poll"}, query.phrases)
	require.Len(t, query.filters, 2)
	require.True(t, query.hasText())

	// Filters alone are enough to search with
	query = parseSearchQuery("from:me")
	require.False(t, query.hasText())
	require.False(t, query.isEmpty())
	require.True(t, query.isFiltered())
}

// TestHasWebLink confirms that mentions and hashtags are not counted as links
func TestHasWebLink(t *testing.T) {
	require.True(t, hasWebLink(`<p>Read <a href="https://news.example/story">this</a></p>`))
	require.False(t, hasWebLink(`<p>Hi <a href="https://remote.example/ann" class="u-url mention">@ann</a></p>`))
	require.False(t, hasWebLink(`<p><a href="https://localhost/tags/soup" class="mention hashtag" rel="tag">#soup</a></p>`))
	require.False(t, hasWebLink(`<p>No links</p>`))
}
