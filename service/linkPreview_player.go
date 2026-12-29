package service

import (
	"context"
	"net/url"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/sherlock/metadata"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/oembed"
)

// LoadOrFetch returns a link's preview with its player known, reading the page now when no fresh record knows it
func (service LinkPreview) LoadOrFetch(ctx context.Context, link string) (model.LinkPreview, error) {

	const location = "service.LinkPreview.LoadOrFetch"

	preview, err := service.LoadByURL(ctx, link)

	if err == nil && preview.KnowsPlayer() {
		return preview, nil
	}

	if (err != nil) && !derp.IsNotFound(err) {
		return model.LinkPreview{}, derp.Wrap(err, location, "Loading cached preview", link)
	}

	// A record read before players were recorded is read again
	preview = service.Fetch(ctx, link, time.Now())

	// A preview that cannot be cached still plays
	if err := service.Save(ctx, preview); err != nil {
		derp.Report(derp.Wrap(err, location, "Saving preview", link))
	}

	return preview, nil
}

// MayPlay returns TRUE when a link is known to have a player, or when a feed item links to a
// page on a known oEmbed provider.  A feed item's other unknown links are read in the background.
func (service LinkPreview) MayPlay(ctx context.Context, session data.Session, link string, isFeedItem bool) bool {

	const location = "service.LinkPreview.MayPlay"

	if !IsLinkPreviewURL(link) {
		return false
	}

	preview, err := service.LoadByURL(ctx, link)

	if err == nil && preview.KnowsPlayer() {
		return preview.HasPlayer()
	}

	if (err != nil) && !derp.IsNotFound(err) {
		derp.Report(derp.Wrap(err, location, "Loading cached preview", link))
		return false
	}

	// RULE: Only a feed item's link is guessed or read here; other links play once something else has read them
	if !isFeedItem {
		return false
	}

	// A registry match costs no request, and the click reads the page
	if _, found := oembed.DefaultRegistry().Find(link); found {
		return true
	}

	service.QueueFetch(session, link)
	return false
}

// setLinkPlayer records how a page plays, from its embed and its kind
func setLinkPlayer(preview *model.LinkPreview, page metadata.Preview) {

	preview.PlayerType = model.LinkPlayerNone

	embed := page.Embed

	if embed == nil {
		return
	}

	switch embed.Mode {

	case metadata.EmbedIframe:

		// RULE: Only a video or audio page plays, so an article's or a post's own frame is never offered
		if (page.Kind != metadata.KindVideo) && (page.Kind != metadata.KindAudio) {
			return
		}

		// RULE: A frame comes only from an https address
		if !isHTTPSURL(embed.IframeURL) {
			return
		}

		preview.PlayerType = model.LinkPlayerIframe
		preview.PlayerURL = embed.IframeURL

	case metadata.EmbedStream:

		// RULE: Every address handed to clients is http or https
		if !IsLinkPreviewURL(embed.StreamURL) {
			return
		}

		preview.PlayerType = model.LinkPlayerVideo
		preview.PlayerURL = embed.StreamURL

		if page.Kind == metadata.KindAudio {
			preview.PlayerType = model.LinkPlayerAudio
		}

	default:
		// RULE: Provider markup is never played, because the frame is always built here
		return
	}

	if (embed.Width > 0) && (embed.Height > 0) {
		preview.PlayerWidth = embed.Width
		preview.PlayerHeight = embed.Height
	}
}

// isHTTPSURL returns TRUE for an absolute https address with a host, of a sensible length
func isHTTPSURL(address string) bool {

	if !IsLinkPreviewURL(address) {
		return false
	}

	parsed, err := url.Parse(address)

	if err != nil {
		return false
	}

	return parsed.Scheme == "https"
}
