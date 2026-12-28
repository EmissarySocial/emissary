package mastodon

import (
	"strings"
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// newRemoteArticle returns an Article document as another server would send it
func newRemoteArticle() streams.Document {
	return streams.NewDocument(map[string]any{
		"id":      "https://blog.example.org/ap/posts/42",
		"type":    "Article",
		"url":     "https://blog.example.org/2026/hello-world",
		"name":    "Ham & Eggs",
		"summary": "<p>A first post.</p>",
		"content": "<h1>Hello</h1><p>The whole article.</p>",
		"image":   map[string]any{"type": "Image", "url": "https://blog.example.org/cover.jpg"},
	})
}

// TestIsRemoteArticle accepts an Article and rejects a Note
func TestIsRemoteArticle(t *testing.T) {
	require.True(t, isRemoteArticle(newRemoteArticle()))
	require.False(t, isRemoteArticle(streams.NewDocument(map[string]any{"type": "Note"})))
}

// TestApplyRemoteArticle checks that the summary is a teaser, not a content warning, and fills the card
func TestApplyRemoteArticle(t *testing.T) {

	// Start from a status that shows the summary as a content warning
	status := object.Status{
		SpoilerText: "A first post.",
		Sensitive:   true,
		Account:     object.Account{DisplayName: "Ada", URL: "https://blog.example.org/@ada"},
	}

	// Present the article
	applyRemoteArticle(&status, newRemoteArticle())

	// Confirm the warning is gone and the text is the title and teaser
	require.Equal(t, "", status.SpoilerText)
	require.False(t, status.Sensitive)
	require.Equal(t, `<p><a href="https://blog.example.org/2026/hello-world" rel="nofollow noopener noreferrer">Ham &amp; Eggs</a></p><p>A first post.</p>`, status.Content)

	// Confirm the card names the article and its author
	require.NotNil(t, status.Card)
	require.Equal(t, "Ham & Eggs", status.Card.Title)
	require.Equal(t, "A first post.", status.Card.Description)
	require.Equal(t, "https://blog.example.org/cover.jpg", status.Card.Image)
	require.Equal(t, "blog.example.org", status.Card.ProviderName)
	require.Equal(t, []object.PreviewCardAuthor{{Name: "Ada", URL: "https://blog.example.org/@ada"}}, status.Card.Authors)
}

// TestApplyRemoteArticle_FallsBackToID uses the ActivityPub ID when the article has no url
func TestApplyRemoteArticle_FallsBackToID(t *testing.T) {

	status := object.Status{}
	applyRemoteArticle(&status, streams.NewDocument(map[string]any{"id": "https://blog.example.org/ap/posts/7", "type": "Article"}))

	require.Equal(t, "https://blog.example.org/ap/posts/7", status.Card.URL)
	require.Equal(t, articleUntitled, status.Card.Title)
}

// TestDocumentToStatus_Article confirms that profiles, threads and single posts show an article's summary as a teaser
func TestDocumentToStatus_Article(t *testing.T) {

	// Build the status for an article
	account := object.Account{DisplayName: "Ada", URL: "https://blog.example.org/@ada"}
	status := documentToStatus(newRemoteArticle(), account)

	// Confirm that it is a title, teaser and card, with no content warning
	require.Equal(t, "", status.SpoilerText)
	require.False(t, status.Sensitive)
	require.Contains(t, status.Content, "Ham &amp; Eggs")
	require.NotNil(t, status.Card)
	require.Equal(t, []object.PreviewCardAuthor{{Name: "Ada", URL: "https://blog.example.org/@ada"}}, status.Card.Authors)
}

// TestDocumentToStatus_NoteKeepsWarning confirms that a Note's summary stays a content warning
func TestDocumentToStatus_NoteKeepsWarning(t *testing.T) {

	// Build the status for a note with a content warning
	status := documentToStatus(streams.NewDocument(map[string]any{
		"id":      "https://social.example.org/notes/1",
		"type":    "Note",
		"summary": "Spoilers",
		"content": "<p>The butler did it.</p>",
	}), object.Account{})

	// Confirm that the warning and the text are untouched
	require.Equal(t, "Spoilers", status.SpoilerText)
	require.True(t, status.Sensitive)
	require.Equal(t, "<p>The butler did it.</p>", status.Content)
	require.Nil(t, status.Card)
}

// TestApplyRemoteArticle_EdgeCases covers an article with nothing in it, and one with only an icon
func TestApplyRemoteArticle_EdgeCases(t *testing.T) {

	t.Run("an article with nothing in it still gets a title and a card", func(t *testing.T) {
		status := object.Status{SpoilerText: "old warning", Sensitive: true}
		applyRemoteArticle(&status, m0Document(map[string]any{"type": "Article"}))

		require.Equal(t, "", status.SpoilerText)
		require.False(t, status.Sensitive)
		require.NotNil(t, status.Card)
		require.NotEmpty(t, status.Card.Title, "an untitled article is given a title to click")
		require.Empty(t, status.Card.Authors)
		require.Equal(t, "", status.Card.Image)
	})

	t.Run("the icon is the cover when there is no image", func(t *testing.T) {
		status := object.Status{}
		applyRemoteArticle(&status, m0Document(map[string]any{
			"id":   "https://other.test/articles/1",
			"type": "Article",
			"name": "Iconic",
			"icon": map[string]any{"type": "Image", "url": "https://other.test/icon.png"},
		}))

		require.Equal(t, "https://other.test/icon.png", status.Card.Image)
		require.Equal(t, "https://other.test/articles/1", status.Card.URL)
	})

	t.Run("a type in another case is not an article", func(t *testing.T) {
		require.False(t, isRemoteArticle(m0Document(map[string]any{"type": "article"})))
		require.False(t, isRemoteArticle(m0Document(nil)))
	})
}

// FuzzApplyRemoteArticle asserts any article becomes a titled link with a card, and never a content warning
func FuzzApplyRemoteArticle(f *testing.F) {

	f.Add("https://blog.example.org/2026/hello-world", "Ham & Eggs", "<p>A first post.</p>", "<h1>Hello</h1>", "https://blog.example.org/cover.jpg")
	f.Add("", "", "", "", "")
	f.Add("javascript:alert(1)", "<script>x</script>", "\"><img>", "\xff", "data:x")
	f.Add("\x00", " \t\n", "&amp;", "<p>"+"long "+"</p>", "//relative")

	f.Fuzz(func(t *testing.T, articleURL string, name string, summary string, content string, image string) {

		status := object.Status{SpoilerText: summary, Sensitive: true}

		applyRemoteArticle(&status, m0Document(map[string]any{
			"type":    "Article",
			"url":     articleURL,
			"name":    name,
			"summary": summary,
			"content": content,
			"image":   map[string]any{"type": "Image", "url": image},
		}))

		require.Equal(t, "", status.SpoilerText)
		require.False(t, status.Sensitive)
		require.NotNil(t, status.Card)
		require.True(t, strings.HasPrefix(status.Content, `<p><a href="`))
		require.NotContains(t, status.Content, "<script")
		require.NotContains(t, status.Content, "<img")
	})
}
