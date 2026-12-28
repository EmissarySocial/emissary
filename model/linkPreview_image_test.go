package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLinkPreview_HasImage(t *testing.T) {
	require.False(t, LinkPreview{}.HasImage())
	require.True(t, LinkPreview{Image: "https://example.com/a.jpg"}.HasImage())
}

func TestLinkPreview_ImageAspectRatio(t *testing.T) {
	require.Equal(t, "", LinkPreview{}.ImageAspectRatio())
	require.Equal(t, "", LinkPreview{ImageWidth: 1200}.ImageAspectRatio())
	require.Equal(t, "", LinkPreview{ImageWidth: -4, ImageHeight: 3}.ImageAspectRatio())
	require.Equal(t, "1.9048", LinkPreview{ImageWidth: 1200, ImageHeight: 630}.ImageAspectRatio())
}
