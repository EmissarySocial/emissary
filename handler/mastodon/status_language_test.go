package mastodon

import (
	"testing"

	"github.com/benpate/hannibal/streams"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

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
			require.Equal(t, testCase.expected, documentLanguage(streams.NewDocument(testCase.document)))
		})
	}
}

// TestDocumentToStatus_Language confirms a post loaded on its own reports its language
func TestDocumentToStatus_Language(t *testing.T) {

	document := streams.NewDocument(map[string]any{
		"id":         "https://example.social/notes/1",
		"type":       "Note",
		"content":    "<p>Hallo</p>",
		"contentMap": map[string]any{"de": "<p>Hallo</p>"},
	})

	require.Equal(t, "de", documentToStatus(document, object.Account{}).Language)
}
