package mastodon

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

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
