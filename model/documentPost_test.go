package model

import (
	"testing"
	"time"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestDocumentFacts confirms what filters are told about a post from another server
func TestDocumentFacts(t *testing.T) {

	date := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	facts := DocumentFacts(streams.NewDocument(map[string]any{
		"type":         "Note",
		"attributedTo": "https://remote.example/ann",
		"inReplyTo":    "https://remote.example/notes/1",
		"summary":      "Spoilers",
		"content":      `<p><a href="https://news.example/story">Story</a></p>`,
		"contentMap":   map[string]any{"en": `<p><a href="https://news.example/story">Story</a></p>`},
		"attachment": []any{
			map[string]any{"type": "Document", "mediaType": "video/mp4", "url": "https://remote.example/movie.mp4"},
			map[string]any{"type": "Link", "href": "https://remote.example/page"},
			map[string]any{"type": "Image"},
		},
	}), date)

	require.Equal(t, PostFacts{
		Author:    "https://remote.example/ann",
		Date:      date,
		Language:  "en",
		Media:     []string{"video"},
		Link:      true,
		Reply:     true,
		Sensitive: true,
	}, facts)

	// An article's summary is its teaser, not a warning
	require.False(t, DocumentFacts(streams.NewDocument(map[string]any{"type": "Article", "summary": "Read on"}), date).Sensitive)
	require.True(t, DocumentFacts(streams.NewDocument(map[string]any{"type": "Question"}), date).Poll)
}

// TestAttachmentMediaType confirms the kind of each attached file, and that a link is not one
func TestAttachmentMediaType(t *testing.T) {

	tests := []struct {
		objectType string
		mediaType  string
		expected   string
	}{
		{vocab.ObjectTypeDocument, "image/png", "image"},
		{vocab.ObjectTypeDocument, "video/mp4", "video"},
		{vocab.ObjectTypeImage, "audio/mpeg", "audio"}, // The MIME type wins
		{vocab.ObjectTypeVideo, "", "video"},
		{vocab.ObjectTypeAudio, "", "audio"},
		{vocab.ObjectTypeImage, "", "image"},
		{vocab.ObjectTypeDocument, "", "image"},
		{"Link", "image/png", ""},
		{"", "", ""},
	}

	for _, test := range tests {
		attachment := streams.NewDocument(map[string]any{"type": test.objectType, "mediaType": test.mediaType})
		require.Equal(t, test.expected, AttachmentMediaType(attachment), test.objectType+" "+test.mediaType)
	}
}

// TestDocumentAuthorURL covers attributedTo, the actor fallback, and neither.
func TestDocumentAuthorURL(t *testing.T) {

	byAttribution := streams.NewDocument(map[string]any{"type": "Note", "id": "https://example.com/n/1", "attributedTo": "https://example.com/users/ben", "actor": "https://example.com/users/other"})
	require.Equal(t, "https://example.com/users/ben", DocumentAuthorURL(byAttribution))

	byActor := streams.NewDocument(map[string]any{"type": "Note", "id": "https://example.com/n/2", "actor": "https://example.com/users/amy"})
	require.Equal(t, "https://example.com/users/amy", DocumentAuthorURL(byActor))

	neither := streams.NewDocument(map[string]any{"type": "Note", "id": "https://example.com/n/3"})
	require.Equal(t, "", DocumentAuthorURL(neither))
}

// TestDocumentLanguage confirms a post's language is read from its contentMap, as Mastodon sends it
func TestDocumentLanguage(t *testing.T) {

	testCases := map[string]struct {
		document map[string]any
		expected string
	}{
		"one language": {
			document: map[string]any{"content": "<p>Hallo</p>", "contentMap": map[string]any{"de": "<p>Hallo</p>"}},
			expected: "de",
		},
		"regional tag": {
			document: map[string]any{"content": "<p>Olá</p>", "contentMap": map[string]any{"pt-BR": "<p>Olá</p>"}},
			expected: "pt",
		},
		"several, matching the content": {
			document: map[string]any{"content": "<p>Bonjour</p>", "contentMap": map[string]any{"en": "<p>Hello</p>", "fr": "<p>Bonjour</p>"}},
			expected: "fr",
		},
		"several, none matching": {
			document: map[string]any{"content": "<p>Hi</p>", "contentMap": map[string]any{"fr": "<p>Bonjour</p>", "de": "<p>Hallo</p>"}},
			expected: "de",
		},
		"undetermined": {
			document: map[string]any{"content": "<p>?</p>", "contentMap": map[string]any{"und": "<p>?</p>"}},
			expected: "",
		},
		"no contentMap": {
			document: map[string]any{"content": "<p>Hi</p>"},
			expected: "",
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, testCase.expected, DocumentLanguage(streams.NewDocument(testCase.document)))
		})
	}
}

// TestHasWebLink confirms that mentions and hashtags are not counted as links
func TestHasWebLink(t *testing.T) {
	require.True(t, HasWebLink(`<p>Read <a href="https://news.example/story">this</a></p>`))
	require.False(t, HasWebLink(`<p>Hi <a href="https://remote.example/ann" class="u-url mention">@ann</a></p>`))
	require.False(t, HasWebLink(`<p><a href="https://localhost/tags/soup" class="mention hashtag" rel="tag">#soup</a></p>`))
	require.False(t, HasWebLink(`<p>No links</p>`))
}

// TestSameHost confirms that only two web addresses on one host match
func TestSameHost(t *testing.T) {
	require.True(t, SameHost("https://remote.example/ann", "https://remote.example/notes/1"))
	require.False(t, SameHost("https://remote.example/ann", "https://evil.example/notes/1"))
	require.False(t, SameHost("https://remote.example/ann", "https://remote.example.evil.example/notes/1"))
	require.False(t, SameHost("mailto:ann@remote.example", "https://remote.example/notes/1"))
	require.False(t, SameHost("", ""))
}
