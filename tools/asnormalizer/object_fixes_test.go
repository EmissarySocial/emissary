package asnormalizer

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// unreachableClient is a streams.Client whose every Load fails, as an offline author's server does
type unreachableClient struct{}

// SetRootClient does nothing
func (unreachableClient) SetRootClient(streams.Client) {}

// Load always fails
func (unreachableClient) Load(uri string, _ ...any) (streams.Document, error) {
	return streams.NilDocument(), derp.Internal("unreachableClient.Load", "Server is down", uri)
}

// Save does nothing
func (unreachableClient) Save(streams.Document) error { return nil }

// Delete does nothing
func (unreachableClient) Delete(string) error { return nil }

// TestObject_UnloadableAuthorKeepsID keeps the author's ID when the author cannot be loaded
func TestObject_UnloadableAuthorKeepsID(t *testing.T) {

	note := streams.NewDocument(map[string]any{
		"type": "Note", "id": "https://remote.example/notes/1", "content": "hi",
		"attributedTo": "https://remote.example/users/ann",
	})

	result := Object(unreachableClient{}, note)
	require.Equal(t, "https://remote.example/users/ann", result[vocab.PropertyAttributedTo])
}

// TestObject_PrefersThePostsOwnContext reads a wrapped post's own context before its wrapper's
func TestObject_PrefersThePostsOwnContext(t *testing.T) {

	create := streams.NewDocument(map[string]any{
		"type": "Create", "id": "https://remote.example/activities/1", "actor": "https://remote.example/users/ann",
		"object": map[string]any{
			"type": "Note", "id": "https://remote.example/notes/2", "content": "hi",
			"context": "https://remote.example/contexts/thread",
		},
	})

	result := Object(nil, create)
	require.Equal(t, "https://remote.example/contexts/thread", result[vocab.PropertyContext])
}

// TestObject_VideoIsNeverTheImage picks the widest image attachment, even when a wider video follows it
func TestObject_VideoIsNeverTheImage(t *testing.T) {

	note := streams.NewDocument(map[string]any{
		"type": "Note", "id": "https://remote.example/notes/3", "content": "hi",
		"attachment": []any{
			map[string]any{"type": "Document", "mediaType": "image/jpeg", "url": "https://remote.example/small.jpg", "width": 400},
			map[string]any{"type": "Document", "mediaType": "video/mp4", "url": "https://remote.example/clip.mp4", "width": 1920},
			map[string]any{"type": "Document", "mediaType": "image/jpeg", "url": "https://remote.example/large.jpg", "width": 1200},
		},
	})

	image, ok := Object(nil, note)[vocab.PropertyImage].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "https://remote.example/large.jpg", image[vocab.PropertyHref])
}
