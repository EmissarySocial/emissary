package model

import (
	"mime"
	"net/url"
	"slices"

	"github.com/benpate/mediaserver"
	"github.com/benpate/rosetta/convert"
	"github.com/benpate/rosetta/list"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
)

// AttachmentRules defines the rules for downloading an attachment
type AttachmentRules struct {
	Extensions sliceof.String `json:"extensions"` // Allowed extensions.  The first value is used as the default.
	Width      int            `json:"width"`      // Fixed width for all (image, video) downloads
	Height     int            `json:"height"`     // Fixed height for all (image, video) downloads
	Bitrate    int            `json:"bitrate"`    // Fixed bitrate for all (audio, vido) downloads
}

// NewAttachmentRules returns a fully initialized AttachmentRules object
func NewAttachmentRules() AttachmentRules {
	return AttachmentRules{
		Extensions: []string{},
		Width:      0,
		Height:     0,
		Bitrate:    0,
	}
}

// FileSpec applies the attachment rules to a request for the named original, and returns the
// best-matching FileSpec for mediaserver.  A nil address asks for the default rendition.
func (rules AttachmentRules) FileSpec(filename string, address *url.URL, originalExtension string) mediaserver.FileSpec {

	if address == nil {
		address = &url.URL{}
	}

	// RULE: The request chooses only the format and size.  The filename chooses
	// which original is opened, so it comes from the caller, never from the path (BUG-308).
	fullname := list.Slash(address.Path).Last()
	_, extension := list.Dot(fullname).SplitTail()

	// Get query values
	query := address.Query()
	height := convert.Int(query.Get("height"))
	width := convert.Int(query.Get("width"))
	bitrate := convert.Int(query.Get("bitrate"))

	// If Width is defined, use that.
	if rules.Width > 0 {
		width = rules.Width

		// If no height is defined, then don't allow height parameters
		if rules.Height == 0 {
			height = 0
		}
	}

	// If height is defined, use that.
	if rules.Height > 0 {
		height = rules.Height

		// If no width is defined, then don't allow width parameters
		if rules.Width == 0 {
			width = 0
		}
	}

	if rules.Bitrate > 0 {
		bitrate = rules.Bitrate
	}

	// Map duplicate extensions to the canonical value
	switch extension {
	case "jpg":
		extension = "jpeg"
	}

	// Calculate default types if none is provided
	if len(rules.Extensions) == 0 {

		originalType := mime.TypeByExtension(originalExtension)

		switch originalCategory := list.Slash(originalType).First(); originalCategory {

		case "image":
			rules.Extensions = []string{"webp", "png", "jpeg", "gif"}

		case "audio":
			rules.Extensions = []string{"mp3", "opus", "aac", "ogg", "flac"}

		case "video":
			rules.Extensions = []string{"mp4", "webm", "ogv", "webp"}

		}
	}

	// Guarantee that the requested extension is allowed.
	// If not, force the default extension
	if len(rules.Extensions) > 0 {
		if !slices.Contains(rules.Extensions, extension) {
			extension = rules.Extensions[0]
		}
	}

	extension = "." + extension

	// Return the "cleaned" mediaserver.FileSpec object
	result := mediaserver.FileSpec{
		Filename:          filename,
		Extension:         extension,
		Width:             width,
		Height:            height,
		Bitrate:           bitrate,
		OriginalExtension: originalExtension,
		Metadata:          mapof.NewString(),
		Cache:             true,
	}

	return result
}
