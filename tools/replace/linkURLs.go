package replace

import (
	stdhtml "html"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// urlPattern matches an http or https URL in decoded text, ending at whitespace or at a character
// that could close an attribute or start a tag
var urlPattern = regexp.MustCompile(`https?://[^\s\p{Z}<>"]+`)

// urlTrailingPunctuation lists the characters that end a sentence more often than they end a URL
const urlTrailingPunctuation = `.,;:!?'`

// LinkURLs wraps each http or https URL in the text of an HTML document in an anchor. Tags, attribute
// values, and the text inside an <a> or a raw-text element such as <script> are copied unchanged.
func LinkURLs(document string) string {

	// RULE: An empty document has nothing to link
	if document == "" {
		return ""
	}

	var result strings.Builder
	result.Grow(len(document))

	tokenizer := html.NewTokenizer(strings.NewReader(document))
	anchorDepth := 0 // The number of <a> elements that the current token sits inside
	rawText := false // TRUE when the next text token belongs to a raw-text element

	for {

		tokenType := tokenizer.Next()

		// The tokenizer reads from a string, so its only error is the end of the document.
		// Raw holds any unfinished tag that was cut off there.
		if tokenType == html.ErrorToken {
			result.Write(tokenizer.Raw())
			return result.String()
		}

		// Copy every token as written, so nothing outside the text changes. Raw must be read
		// before TagName or Text, because both rewrite the tokenizer's buffer.
		raw := string(tokenizer.Raw())

		switch tokenType {

		case html.TextToken:

			// Text inside a link, or inside an element whose body is not markup, stays as it is
			if (anchorDepth > 0) || rawText || !urlPattern.MatchString(raw) {
				result.WriteString(raw)
				break
			}

			result.WriteString(linkText(string(tokenizer.Text())))

		case html.StartTagToken, html.SelfClosingTagToken:

			result.WriteString(raw)
			name, _ := tokenizer.TagName()
			tag := atom.Lookup(name)

			// A browser ignores the slash in <a/>, so both forms open a link
			if tag == atom.A {
				anchorDepth++
			}

			rawText = isRawTextElement(tag)

		case html.EndTagToken:

			result.WriteString(raw)
			name, _ := tokenizer.TagName()

			if (atom.Lookup(name) == atom.A) && (anchorDepth > 0) {
				anchorDepth--
			}

			rawText = false

		default:
			result.WriteString(raw)
		}
	}
}

// linkText HTML-escapes decoded text, wrapping each URL it contains in an anchor
func linkText(text string) string {

	var result strings.Builder
	last := 0

	for _, match := range urlPattern.FindAllStringIndex(text, -1) {

		start := match[0]
		url := trimURL(text[start:match[1]])

		// A scheme with nothing after it is not a link
		if !hasHost(url) {
			continue
		}

		result.WriteString(stdhtml.EscapeString(text[last:start]))
		writeAnchor(&result, url)
		last = start + len(url)
	}

	result.WriteString(stdhtml.EscapeString(text[last:]))
	return result.String()
}

// trimURL removes trailing punctuation from a URL, along with any closing parenthesis that it did not open
func trimURL(url string) string {

	for url != "" {

		last := url[len(url)-1]

		switch {

		case strings.IndexByte(urlTrailingPunctuation, last) >= 0:
			url = url[:len(url)-1]

		case (last == ')') && (strings.Count(url, "(") < strings.Count(url, ")")):
			url = url[:len(url)-1]

		default:
			return url
		}
	}

	return url
}

// hasHost returns TRUE if anything follows the URL's scheme
func hasHost(url string) bool {

	index := strings.Index(url, "://")

	if index < 0 {
		return false
	}

	return len(url) > index+len("://")
}

// writeAnchor writes a link to the URL, labelled with the URL itself
func writeAnchor(result *strings.Builder, url string) {

	escaped := stdhtml.EscapeString(url)

	result.WriteString(`<a href="`)
	result.WriteString(escaped)
	result.WriteString(`">`)
	result.WriteString(escaped)
	result.WriteString(`</a>`)
}

// isRawTextElement returns TRUE for the elements whose body the tokenizer reads as text rather than markup
func isRawTextElement(tag atom.Atom) bool {

	switch tag {

	case atom.Iframe, atom.Noembed, atom.Noframes, atom.Noscript, atom.Plaintext,
		atom.Script, atom.Style, atom.Textarea, atom.Title, atom.Xmp:
		return true
	}

	return false
}
