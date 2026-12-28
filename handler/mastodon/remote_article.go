package mastodon

import (
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/toot/object"
)

// isRemoteArticle returns TRUE for a document from another server that is a long-form article
func isRemoteArticle(document streams.Document) bool {
	return document.Type() == vocab.ObjectTypeArticle
}

// applyRemoteArticle shows an article from another server the same way as a local one
func applyRemoteArticle(status *object.Status, document streams.Document) {

	// Find the article's own page, falling back to its ActivityPub ID
	articleURL := document.URL()

	if articleURL == "" {
		articleURL = document.ID()
	}

	// Find the cover: the article's image, else its icon
	coverURL := document.Image().URL()

	if coverURL == "" {
		coverURL = document.Icon().URL()
	}

	// Present it like a local article. The author is the status's account, which is already
	// loaded, so naming them costs no fetch.
	presentArticle(status, articleView{
		URL:        articleURL,
		Title:      document.Name(),
		Teaser:     teaserOf(document.Summary(), document.Content()),
		ImageURL:   articleImage(status, coverURL),
		AuthorName: status.Account.DisplayName,
		AuthorURL:  status.Account.URL,
	})
}
