package model

import "strconv"

// HasImage returns TRUE if the page names a preview picture
func (preview LinkPreview) HasImage() bool {
	return preview.Image != ""
}

// ImageAspectRatio returns the preview picture's width divided by its height, as a decimal for
// a CSS aspect-ratio, or an empty string when the page did not give both
func (preview LinkPreview) ImageAspectRatio() string {

	if (preview.ImageWidth <= 0) || (preview.ImageHeight <= 0) {
		return ""
	}

	return strconv.FormatFloat(float64(preview.ImageWidth)/float64(preview.ImageHeight), 'f', 4, 64)
}
