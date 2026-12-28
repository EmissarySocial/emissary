package model

import (
	"net/url"
	"strconv"
)

// KnowsPlayer returns TRUE once the page has been read for a player, whether or not it has one
func (preview LinkPreview) KnowsPlayer() bool {
	return preview.PlayerType != ""
}

// HasPlayer returns TRUE when the page has something to play
func (preview LinkPreview) HasPlayer() bool {
	switch preview.PlayerType {
	case LinkPlayerIframe, LinkPlayerVideo, LinkPlayerAudio:
		return preview.PlayerURL != ""
	}

	return false
}

// PlaysInFrame returns TRUE when the page plays in the provider's own frame
func (preview LinkPreview) PlaysInFrame() bool {
	return (preview.PlayerType == LinkPlayerIframe) && (preview.PlayerURL != "")
}

// PlaysVideo returns TRUE when the page plays a video file
func (preview LinkPreview) PlaysVideo() bool {
	return (preview.PlayerType == LinkPlayerVideo) && (preview.PlayerURL != "")
}

// PlaysAudio returns TRUE when the page plays an audio file
func (preview LinkPreview) PlaysAudio() bool {
	return (preview.PlayerType == LinkPlayerAudio) && (preview.PlayerURL != "")
}

// PlayerAutoplayURL returns the frame address with autoplay requested, because the reader has already clicked Play
func (preview LinkPreview) PlayerAutoplayURL() string {

	parsed, err := url.Parse(preview.PlayerURL)

	if err != nil {
		return preview.PlayerURL
	}

	// Providers that do not know the parameter ignore it
	query := parsed.Query()
	query.Set("autoplay", "1")
	parsed.RawQuery = query.Encode()

	return parsed.String()
}

// PlayerAspectRatio returns the player's width over its height, as a decimal for html/template's CSS
// filter, which refuses a "/".  An unknown size is 16:9.
func (preview LinkPreview) PlayerAspectRatio() string {

	if (preview.PlayerWidth <= 0) || (preview.PlayerHeight <= 0) {
		return "1.7778"
	}

	return strconv.FormatFloat(float64(preview.PlayerWidth)/float64(preview.PlayerHeight), 'f', 4, 64)
}
