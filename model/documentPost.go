package model

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
)

// webLink matches each link in a post, with the attributes that say what kind it is
var webLink = regexp.MustCompile(`(?i)<a\s[^>]*>`)

// DocumentFacts returns what filters check about a post from another server, published on the date given
func DocumentFacts(document streams.Document, date time.Time) PostFacts {

	facts := PostFacts{
		Author:   DocumentAuthorURL(document),
		Date:     date,
		Language: DocumentLanguage(document),
		Poll:     document.Type() == vocab.ActivityTypeQuestion,
		Link:     HasWebLink(document.Content()),
		Reply:    document.InReplyTo().ID() != "",

		// RULE: An article's summary is its teaser, not a content warning
		Sensitive: document.Get("sensitive").Bool() || (document.Summary() != "" && document.Type() != vocab.ObjectTypeArticle),
	}

	// List the kind of each file that can be shown
	for attachment := range document.Attachment().Range() {
		if mediaType := AttachmentMediaType(attachment); mediaType != "" && attachment.URL() != "" {
			facts.Media = append(facts.Media, mediaType)
		}
	}

	// Just the facts, ma'am
	return facts
}

// DocumentAuthorURL returns the address of a post's author, taken from attributedTo or else actor
func DocumentAuthorURL(document streams.Document) string {

	if authorURL := document.AttributedTo().ID(); authorURL != "" {
		return authorURL
	}

	return document.ActorID()
}

// DocumentLanguage returns the two-letter language of a post, read from its contentMap, or "" if it names none
func DocumentLanguage(document streams.Document) string {

	// Read the languages the post offers its content in, in a steady order
	contentMap := document.Get(vocab.PropertyContentMap).Map()
	languages := make([]string, 0, len(contentMap))

	for language := range contentMap {
		if base := LanguageBase(language); base != "" && base != "und" {
			languages = append(languages, language)
		}
	}

	// RULE: A post that names no language has none to report
	if len(languages) == 0 {
		return ""
	}

	slices.Sort(languages)

	// Prefer the language whose text is the post's content, since a post may carry several.
	// Compare raw values, because String() strips the HTML that the map's values keep.
	content, _ := document.Get(vocab.PropertyContent).Value().(string) // a missing content matches nothing

	for _, language := range languages {
		if text, isString := contentMap[language].(string); isString && text == content {
			return LanguageBase(language)
		}
	}

	// Otherwise any of them will do
	return LanguageBase(languages[0])
}

// AttachmentMediaType returns "image", "video", or "audio" for a file attached to a post, or "" for an
// attachment that is not a file, such as a link
func AttachmentMediaType(attachment streams.Document) string {

	// RULE: A post can also attach a bare Link, such as a link preview, which is no file at all
	switch attachment.Type() {
	case vocab.ObjectTypeImage, vocab.ObjectTypeVideo, vocab.ObjectTypeAudio, vocab.ObjectTypeDocument:
	default:
		return ""
	}

	// The MIME type comes first, because some servers misreport the object type
	switch mediaType := attachment.MediaType(); {
	case strings.HasPrefix(mediaType, "image/"):
		return "image"
	case strings.HasPrefix(mediaType, "video/"):
		return "video"
	case strings.HasPrefix(mediaType, "audio/"):
		return "audio"
	}

	switch attachment.Type() {
	case vocab.ObjectTypeVideo:
		return "video"
	case vocab.ObjectTypeAudio:
		return "audio"
	}

	// Worth a thousand words
	return "image"
}

// HasWebLink returns TRUE if the HTML links to a web page. Mentions and hashtags are links too, but not
// to web pages.
func HasWebLink(html string) bool {

	for _, link := range webLink.FindAllString(html, -1) {

		if lower := strings.ToLower(link); strings.Contains(lower, "href=") && !strings.Contains(lower, "mention") && !strings.Contains(lower, "hashtag") {
			return true
		}
	}

	return false
}

// SameHost returns TRUE if both addresses are web URLs on the same host
func SameHost(left string, right string) bool {

	leftURL, err := url.Parse(left)

	if err != nil || (leftURL.Scheme != "https" && leftURL.Scheme != "http") || leftURL.Host == "" {
		return false
	}

	rightURL, err := url.Parse(right)

	if err != nil {
		return false
	}

	return leftURL.Host == rightURL.Host
}
