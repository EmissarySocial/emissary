package mastodon

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestHasWebLink confirms that mentions and hashtags are not counted as links
func TestHasWebLink(t *testing.T) {
	require.True(t, hasWebLink(`<p>Read <a href="https://news.example/story">this</a></p>`))
	require.False(t, hasWebLink(`<p>Hi <a href="https://remote.example/ann" class="u-url mention">@ann</a></p>`))
	require.False(t, hasWebLink(`<p><a href="https://localhost/tags/soup" class="mention hashtag" rel="tag">#soup</a></p>`))
	require.False(t, hasWebLink(`<p>No links</p>`))
}
