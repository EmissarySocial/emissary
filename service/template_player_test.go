package service

import (
	"bytes"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// playerBuilder is the smallest dot that the inbox's player renders against
type playerBuilder struct {
	link    string
	preview model.LinkPreview
}

// QueryParam returns the simulated ?url=
func (builder playerBuilder) QueryParam(name string) string {
	if name == "url" {
		return builder.link
	}
	return ""
}

// LinkPreview returns the simulated preview
func (builder playerBuilder) LinkPreview(_ string) model.LinkPreview {
	return builder.preview
}

// renderInboxTemplate executes one of the default inbox's templates against a dot
func renderInboxTemplate(t *testing.T, name string, dot any) string {

	t.Helper()

	templateService := loadProfileTabsTemplates(t, nil)
	inbox, exists := templateService.templatePrep["user-inbox"]
	require.True(t, exists, "user-inbox is not loaded")

	var buffer bytes.Buffer
	require.NoError(t, inbox.HTMLTemplate.ExecuteTemplate(&buffer, name, dot))
	return buffer.String()
}

// TestInboxPlayer_Frame confirms the frame is built from the checked address, sandboxed, and asked to play at once
func TestInboxPlayer_Frame(t *testing.T) {

	html := renderInboxTemplate(t, "player", playerBuilder{
		link: "https://video.example/watch?v=1",
		preview: model.LinkPreview{
			Title:        `A "Good" Video`,
			PlayerType:   model.LinkPlayerIframe,
			PlayerURL:    "https://player.example/embed/abc",
			PlayerWidth:  640,
			PlayerHeight: 480,
		},
	})

	require.Contains(t, html, `src="https://player.example/embed/abc?autoplay=1"`)
	require.Contains(t, html, `sandbox="allow-scripts allow-same-origin allow-presentation allow-popups allow-popups-to-escape-sandbox"`)
	require.Contains(t, html, `allow="autoplay; encrypted-media; picture-in-picture; fullscreen"`)
	require.Contains(t, html, `referrerpolicy="strict-origin-when-cross-origin"`)
	require.Contains(t, html, `aspect-ratio:1.3333; width:min(100%, calc(75vh * 1.3333))`)
	require.Contains(t, html, `title="A &#34;Good&#34; Video"`)
	require.Equal(t, 1, bytes.Count([]byte(html), []byte("<iframe")))
}

// TestInboxPlayer_Files confirms that media files play in the browser's own players
func TestInboxPlayer_Files(t *testing.T) {

	video := renderInboxTemplate(t, "player", playerBuilder{preview: model.LinkPreview{PlayerType: model.LinkPlayerVideo, PlayerURL: "https://cdn.example/movie.mp4"}})
	require.Contains(t, video, `<video controls autoplay`)
	require.Contains(t, video, `src="https://cdn.example/movie.mp4"`)
	require.NotContains(t, video, "<iframe")

	audio := renderInboxTemplate(t, "player", playerBuilder{preview: model.LinkPreview{PlayerType: model.LinkPlayerAudio, PlayerURL: "https://cdn.example/song.mp3"}})
	require.Contains(t, audio, `<audio controls autoplay`)
	require.Contains(t, audio, `src="https://cdn.example/song.mp3"`)
}

// TestInboxPlayer_NothingToPlay confirms a page with no player becomes a link to it, and a hostile link is filtered
func TestInboxPlayer_NothingToPlay(t *testing.T) {

	html := renderInboxTemplate(t, "player", playerBuilder{link: "https://news.example/story", preview: model.LinkPreview{PlayerType: model.LinkPlayerNone}})
	require.Contains(t, html, `href="https://news.example/story"`)
	require.NotContains(t, html, "<iframe")

	hostile := renderInboxTemplate(t, "player", playerBuilder{link: "javascript:alert(1)", preview: model.LinkPreview{PlayerType: model.LinkPlayerNone}})
	require.NotContains(t, hostile, "javascript:")
}

// TestInboxPlayer_Facade confirms that the poster asks for the player only on a click, with its link encoded
func TestInboxPlayer_Facade(t *testing.T) {

	document := streams.NewDocument(mapof.Any{
		"id":    "https://feed.example/videos.xml#abc",
		"type":  "Video",
		"url":   "https://www.youtube.com/watch?v=dQw4w9WgXcQ&t=5",
		"image": mapof.Any{"type": "Image", "url": "https://i.ytimg.com/vi/dQw4w9WgXcQ/hqdefault.jpg"},
	})

	html := renderInboxTemplate(t, "browse-player", document)
	require.Contains(t, html, `hx-get="/@me/newsfeed/player?url=https%3A%2F%2Fwww.youtube.com%2Fwatch%3Fv%3DdQw4w9WgXcQ%26t%3D5"`)
	require.Contains(t, html, `hx-trigger="click, keyup[key=='Enter']"`)
	require.Contains(t, html, `src="https://i.ytimg.com/vi/dQw4w9WgXcQ/hqdefault.jpg"`)
	require.NotContains(t, html, "<iframe")
}
