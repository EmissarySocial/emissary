package service

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestInboxImages_SizedImageReservesItsBox confirms an image with a size is drawn at that ratio
func TestInboxImages_SizedImageReservesItsBox(t *testing.T) {

	document := streams.NewDocument(mapof.Any{
		"id":    "https://feed.example/videos.xml#abc",
		"type":  "Video",
		"image": mapof.Any{"type": "Image", "url": "https://i.example/abc.jpg", "width": 480, "height": 360},
	})

	for _, name := range []string{"browse-attachments", "browse-player"} {
		html := renderInboxTemplate(t, name, document)
		require.Contains(t, html, `width="480"`, name)
		require.Contains(t, html, `height="360"`, name)
		require.Contains(t, html, `loading="lazy"`, name)
		require.NotContains(t, html, "16/9", name)
	}
}

// TestInboxImages_UnsizedImageIsCropped confirms an image with no size is drawn in a 16:9 box
func TestInboxImages_UnsizedImageIsCropped(t *testing.T) {

	document := streams.NewDocument(mapof.Any{
		"id":    "https://feed.example/podcast.xml#ep1",
		"type":  "Note",
		"image": mapof.Any{"type": "Image", "url": "https://i.example/cover.jpg"},
	})

	for _, name := range []string{"browse-attachments", "browse-player"} {
		html := renderInboxTemplate(t, name, document)
		require.Contains(t, html, "aspect-ratio:16/9", name)
		require.Contains(t, html, `loading="lazy"`, name)
		require.NotContains(t, html, "width=", name)
	}
}

// TestInboxImages_Attachments confirms each image attachment reserves its box, sized or not
func TestInboxImages_Attachments(t *testing.T) {

	document := streams.NewDocument(mapof.Any{
		"id":   "https://feed.example/rss#story",
		"type": "Article",
		"attachment": []any{
			mapof.Any{"type": "Document", "mediaType": "image/jpeg", "url": "https://i.example/a.jpg", "width": 1050, "height": 550},
			mapof.Any{"type": "Document", "mediaType": "image/jpeg", "url": "https://i.example/b.jpg"},
		},
	})

	html := renderInboxTemplate(t, "browse-attachments", document)
	require.Contains(t, html, `width="1050"`)
	require.Contains(t, html, `height="550"`)
	require.Contains(t, html, "aspect-ratio:16/9")
	require.NotContains(t, html, "aspect-ratio:0")
}
