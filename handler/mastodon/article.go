package mastodon

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/convert"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/toot/object"
)

const (
	articleExcerptLength = 280                // longest teaser, in characters, shown in the post and the card
	articleUntitled      = "Untitled article" // title shown for an article that has none
)

// isArticle returns TRUE for a long-form article, which the Mastodon API has no type for.
func isArticle(stream *model.Stream) bool {
	return stream.SocialRole == vocab.ObjectTypeArticle || strings.HasPrefix(stream.TemplateID, "article-")
}

// articleView holds the parts of an article that a Mastodon client can show
type articleView struct {
	URL        string // address of the full article
	Title      string // the article's name
	Teaser     string // short plain-text excerpt
	ImageURL   string // cover picture, if any
	AuthorName string // author's display name
	AuthorURL  string // author's profile page
}

// applyArticle turns a Stream's status into the closest thing a Mastodon client can show for an
// article: a short post linking to it, plus a preview card with its title, summary, image and author.
func applyArticle(status *object.Status, stream *model.Stream) {
	presentArticle(status, articleView{
		URL:        stream.URL,
		Title:      stream.Label,
		Teaser:     articleTeaser(stream),
		ImageURL:   articleImage(status, stream.IconURL),
		AuthorName: stream.AttributedTo.Name,
		AuthorURL:  stream.AttributedTo.ProfileURL,
	})
}

// presentArticle replaces a status's text with the article's title and teaser, and adds its preview card
func presentArticle(status *object.Status, view articleView) {

	// Give every article a title to click, even one its author forgot
	view.Title = strings.TrimSpace(view.Title)

	if view.Title == "" {
		view.Title = articleUntitled
	}

	// The title is the article's name, not a content warning
	status.SpoilerText = ""
	status.Sensitive = false

	// The post text is the title as a link, then the teaser
	content := `<p><a href="` + html.EscapeString(view.URL) + `" rel="nofollow noopener noreferrer">` + html.EscapeString(view.Title) + `</a></p>`

	if view.Teaser != "" {
		content += `<p>` + html.EscapeString(view.Teaser) + `</p>`
	}

	// Swap in the new text and card. Extra! Extra! Read all about it!
	status.Content = content
	status.Card = articleCard(status, view)
}

// articleTeaser returns the article's summary, or else the start of its text, as plain text.
func articleTeaser(stream *model.Stream) string {
	return teaserOf(stream.Summary, stream.Content.HTML)
}

// teaserOf returns the summary, or else the start of the HTML's text, as plain text
func teaserOf(summary string, markup string) string {

	if summary = strings.TrimSpace(plainText(summary)); summary != "" {
		return truncateText(summary, articleExcerptLength)
	}

	return truncateText(plainText(markup), articleExcerptLength)
}

// articleCard builds the preview card for an article.
func articleCard(status *object.Status, view articleView) *object.PreviewCard {

	card := &object.PreviewCard{
		URL:         view.URL,
		Title:       view.Title,
		Description: view.Teaser,
		Type:        "link",
		PublishedAt: status.CreatedAt,
		Image:       view.ImageURL,
		Authors:     []object.PreviewCardAuthor{},
	}

	if parsed, err := url.Parse(view.URL); err == nil && parsed.Host != "" {
		card.ProviderName = parsed.Host
		card.ProviderURL = parsed.Scheme + "://" + parsed.Host
	}

	setCardAuthor(card, view.AuthorName, view.AuthorURL)

	return card
}

// setCardAuthor names the author of a preview card
func setCardAuthor(card *object.PreviewCard, name string, profileURL string) {

	card.AuthorName = name
	card.AuthorURL = profileURL
	card.Authors = []object.PreviewCardAuthor{}

	if name != "" {
		card.Authors = append(card.Authors, object.PreviewCardAuthor{Name: name, URL: profileURL})
	}
}

// articleImage returns the article's cover picture: the given cover, else its first uploaded image.
func articleImage(status *object.Status, coverURL string) string {

	if webURL(coverURL) {
		return coverURL
	}

	for _, media := range status.MediaAttachments {
		if media.Type == "image" && webURL(media.URL) {
			return media.URL
		}
	}

	return ""
}

// webURL returns TRUE for an absolute http or https address.
func webURL(address string) bool {

	parsed, err := url.Parse(address)

	if err != nil || parsed == nil {
		return false
	}

	return (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != ""
}

// blockTag matches the opening or closing tag of an element that starts a new line of text.
var blockTag = regexp.MustCompile(`(?i)</?(p|h[1-6]|li|ul|ol|div|br|blockquote|pre|tr|td|th)\b[^>]*>`)

// plainText strips the markup from HTML and collapses its whitespace, keeping words in
// neighbouring blocks apart.
func plainText(markup string) string {
	text := html.UnescapeString(convert.SanitizeText(blockTag.ReplaceAllString(markup, " ")))
	return strings.Join(strings.Fields(text), " ")
}

// truncateText shortens text to at most limit characters, ending with an ellipsis when it cuts.
func truncateText(text string, limit int) string {

	// RULE: With no room for even the ellipsis, there is nothing to show
	if limit <= 0 {
		return ""
	}

	if utf8.RuneCountInString(text) <= limit {
		return text
	}

	runes := []rune(text)
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}
