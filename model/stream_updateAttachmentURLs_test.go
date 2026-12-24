package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestStream_UpdateAttachmentURLs replaces matching values, and leaves blank values alone for an empty remoteURL
func TestStream_UpdateAttachmentURLs(t *testing.T) {

	stream := NewStream()
	stream.IconURL = ""
	stream.Data["image"] = "https://remote.example/cat.jpg"
	stream.Data["caption"] = ""

	// An empty remoteURL changes nothing
	stream.UpdateAttachmentURLs("", "https://local.example/attachments/1")
	require.Equal(t, "", stream.IconURL)
	require.Equal(t, "", stream.Data["caption"])

	// A matching remoteURL is replaced
	stream.UpdateAttachmentURLs("https://remote.example/cat.jpg", "https://local.example/attachments/2")
	require.Equal(t, "https://local.example/attachments/2", stream.Data["image"])
	require.Equal(t, "", stream.Data["caption"])
}
