package model

import (
	"testing"

	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestStream_SharedLinkJSONLD pins the Link attachment for a shared page, and that a Stream sharing none has none
func TestStream_SharedLinkJSONLD(t *testing.T) {

	stream := NewStream()
	require.Nil(t, stream.SharedLinkJSONLD())

	stream.SharedURL = "https://example.com/articles/1"

	require.Equal(t, mapof.Any{
		vocab.PropertyType:      vocab.CoreTypeLink,
		vocab.PropertyHref:      "https://example.com/articles/1",
		vocab.PropertyMediaType: "text/html",
	}, stream.SharedLinkJSONLD())
}
