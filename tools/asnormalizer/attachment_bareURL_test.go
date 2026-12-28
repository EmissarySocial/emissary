package asnormalizer

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestAttachment_BareURL keeps the address of an attachment given as a plain URL, beside a full object
func TestAttachment_BareURL(t *testing.T) {

	document := streams.NewDocument([]any{
		"https://remote.example/cat.jpg",
		map[string]any{"type": "Image", "mediaType": "image/jpeg", "url": "https://remote.example/dog.jpg"},
	})

	result := Attachment(document)

	require.Len(t, result, 2)
	require.Equal(t, "https://remote.example/cat.jpg", result[0][vocab.PropertyURL])
	require.Equal(t, "https://remote.example/dog.jpg", result[1][vocab.PropertyURL])
	require.Equal(t, "image/jpeg", result[1][vocab.PropertyMediaType])
}
