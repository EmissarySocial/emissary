package mastodon

import "github.com/EmissarySocial/emissary/model"

// applyContentWarning writes a client's spoiler text and sensitive flag onto a Stream, whose
// Summary holds its warning only while it is Sensitive
func applyContentWarning(stream *model.Stream, spoilerText string, sensitive bool) {

	// RULE: A Summary that is not a warning is the post's own summary, and an empty spoiler text
	// from the client does not erase it
	if spoilerText != "" {
		stream.Summary = spoilerText
	} else if stream.Sensitive {
		stream.Summary = ""
	}

	// RULE: A warning makes the post sensitive, as it does on Mastodon
	stream.Sensitive = sensitive || (spoilerText != "")
}
