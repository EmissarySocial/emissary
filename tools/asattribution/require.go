package asattribution

import (
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
	"github.com/benpate/uri"
)

// Require returns a Forbidden error when the document, or an object embedded in it, names a first
// author on a host other than its own.  The fetchedURL stands in for a document with no id.
func Require(fetchedURL string, document streams.Document) error {
	return requireFirstAuthor(fetchedURL, document)
}

// requireFirstAuthor checks the first author of each item against the item's own id, or against the
// parentID when it has none, and then checks the objects embedded in it.
func requireFirstAuthor(parentID string, value streams.Document) error {

	const location = "asattribution.requireFirstAuthor"

	for item := range value.Range() {

		// A bare URL or an empty value names no author.  Reading more from it would load it.
		if !item.IsMap() {
			continue
		}

		// An item with no id of its own is spoken for by the document that carries it
		itemID := item.ID()

		if itemID == "" {
			itemID = parentID
		}

		// RULE: A host attributes a post only to its own actors.  Only the first author is checked.
		// NOTE: Forbidden, never NotFound, which makes the cache delete the URL it was loading.
		if authorID := item.AttributedTo().Head().ID(); authorID != "" {
			if uri.NotSameHost(itemID, authorID) {
				return derp.Forbidden(location, "First author must be on the document's own host", itemID, authorID)
			}
		}

		// Check the objects that this item wraps, such as the Note inside a Create
		if err := requireFirstAuthor(itemID, item.Object()); err != nil {
			return err
		}
	}

	// These are the droids we're looking for.
	return nil
}
