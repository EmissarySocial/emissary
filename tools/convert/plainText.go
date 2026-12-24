package convert

import (
	"html"
	"regexp"
	"strings"

	"github.com/benpate/hannibal/streams"
)

// blockTag matches the opening or closing tag of an element that starts a new line of text
var blockTag = regexp.MustCompile(`(?i)</?(p|h[1-6]|li|ul|ol|div|br|blockquote|pre|tr|td|th)\b[^>]*>`)

// PlainText strips the markup from HTML and collapses its whitespace, keeping words in
// neighbouring blocks apart
func PlainText(markup string) string {
	text := html.UnescapeString(SanitizeText(blockTag.ReplaceAllString(markup, " ")))
	return strings.Join(strings.Fields(text), " ")
}

// DocumentText returns the words of a post: its title, content warning and body
func DocumentText(document streams.Document) string {
	return PlainText(document.Name() + " <p>" + document.Summary() + " <p>" + document.Content())
}
