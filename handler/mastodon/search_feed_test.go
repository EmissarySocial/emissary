package mastodon

import (
	"testing"

	"github.com/benpate/data"
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// TestPostText confirms which parts of a post are searched
func TestPostText(t *testing.T) {

	text := postText(streams.NewDocument(map[string]any{
		vocab.PropertyType:    vocab.ObjectTypeNote,
		vocab.PropertySummary: "Holiday",
		vocab.PropertyContent: `<p>José &amp; I love <a class="mention" href="https://secret.example/hidden">#<span>Photography</span></a></p><p>Always</p>`,
	}))

	require.Equal(t, "Holiday José & I love #Photography Always", text)
}

// TestStatusPage confirms that posts are sorted newest first, listed once, and cut into pages
func TestStatusPage(t *testing.T) {

	later := func(data.Session) (object.Status, bool) { return object.Status{}, true }

	found := []foundStatus{
		{url: "b", date: 2},
		{url: "d", date: 4},
		{url: "c", date: 3, build: later},
		{url: "a", date: 1, build: later},
		{url: "b", date: 9, build: later},
	}

	urls := func(limit int, offset int) string {
		result := ""
		for _, item := range statusPage(found, limit, offset) {
			result += item.url
		}
		return result
	}

	require.Equal(t, "dcba", urls(10, 0))
	require.Equal(t, "dc", urls(2, 0))
	require.Equal(t, "ba", urls(2, 2))
	require.Equal(t, "", urls(2, 4))
	require.Equal(t, "", urls(2, 1000))

	// The first copy of a repeated post is the one kept
	require.Nil(t, statusPage(found, 1, 2)[0].build)
}
