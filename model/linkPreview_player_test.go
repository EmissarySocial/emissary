package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestLinkPreview_Player confirms each player predicate, and that a record with no player type knows nothing
func TestLinkPreview_Player(t *testing.T) {

	older := LinkPreview{}
	require.False(t, older.KnowsPlayer())
	require.False(t, older.HasPlayer())

	none := LinkPreview{PlayerType: LinkPlayerNone}
	require.True(t, none.KnowsPlayer())
	require.False(t, none.HasPlayer())

	frame := LinkPreview{PlayerType: LinkPlayerIframe, PlayerURL: "https://player.example/embed/abc"}
	require.True(t, frame.HasPlayer())
	require.True(t, frame.PlaysInFrame())
	require.False(t, frame.PlaysVideo())
	require.False(t, frame.PlaysAudio())

	video := LinkPreview{PlayerType: LinkPlayerVideo, PlayerURL: "https://cdn.example/movie.mp4"}
	require.True(t, video.PlaysVideo())
	require.False(t, video.PlaysInFrame())

	audio := LinkPreview{PlayerType: LinkPlayerAudio, PlayerURL: "https://cdn.example/song.mp3"}
	require.True(t, audio.PlaysAudio())

	// A player type with no address plays nothing
	empty := LinkPreview{PlayerType: LinkPlayerIframe}
	require.False(t, empty.HasPlayer())
	require.False(t, empty.PlaysInFrame())
}

// TestLinkPreview_PlayerAutoplayURL confirms that autoplay is added to the frame's own query
func TestLinkPreview_PlayerAutoplayURL(t *testing.T) {

	plain := LinkPreview{PlayerURL: "https://player.example/embed/abc"}
	require.Equal(t, "https://player.example/embed/abc?autoplay=1", plain.PlayerAutoplayURL())

	withQuery := LinkPreview{PlayerURL: "https://player.example/embed/abc?feature=oembed"}
	require.Equal(t, "https://player.example/embed/abc?autoplay=1&feature=oembed", withQuery.PlayerAutoplayURL())

	already := LinkPreview{PlayerURL: "https://player.example/embed/abc?autoplay=0"}
	require.Equal(t, "https://player.example/embed/abc?autoplay=1", already.PlayerAutoplayURL())
}

// TestLinkPreview_PlayerAspectRatio confirms the ratio is a decimal, and 16:9 when the size is unknown
func TestLinkPreview_PlayerAspectRatio(t *testing.T) {
	require.Equal(t, "1.7778", LinkPreview{}.PlayerAspectRatio())
	require.Equal(t, "1.7778", LinkPreview{PlayerWidth: 1280}.PlayerAspectRatio())
	require.Equal(t, "1.3333", LinkPreview{PlayerWidth: 640, PlayerHeight: 480}.PlayerAspectRatio())
	require.Equal(t, "1.0000", LinkPreview{PlayerWidth: 500, PlayerHeight: 500}.PlayerAspectRatio())
}
