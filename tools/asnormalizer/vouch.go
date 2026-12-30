package asnormalizer

import (
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/uri"
)

// isForeignObject returns TRUE if an unwrapped object names a host other than its wrapper's
func isForeignObject(wrapper streams.Document, object streams.Document) bool {

	objectID := object.ID()

	// An object with no id claims nothing, and one that is its own wrapper was never unwrapped
	if (objectID == "") || (objectID == wrapper.ID()) {
		return false
	}

	return uri.NotSameHost(wrapper.ID(), objectID)
}

// requireVouched returns a Forbidden error when a normalized document names an id, or an author,
// on a host other than the one that served it.
func requireVouched(fetchedID string, normalized map[string]any) error {

	const location = "asnormalizer.requireVouched"

	// NOTE: Every refusal is Forbidden, never NotFound.  The cache deletes the URL it was
	// loading on a NotFound, and a forged document must not be able to trigger that.
	documentID := streams.NewDocument(normalized[vocab.PropertyID]).ID()

	// RULE: Normalizing never moves a document to another host
	if (documentID != "") && (documentID != fetchedID) && uri.NotSameHost(fetchedID, documentID) {
		return derp.Forbidden(location, "Document id must stay on the host that served it", fetchedID, documentID)
	}

	// A document with no author claims nobody's name
	authorID := streams.NewDocument(normalized[vocab.PropertyAttributedTo]).ID()

	if authorID == "" {
		return nil
	}

	// RULE: A host attributes a post only to its own actors
	if uri.NotSameHost(first(documentID, fetchedID), authorID) {
		return derp.Forbidden(location, "Author must be on the document's own host", fetchedID, authorID)
	}

	// Vouched for.
	return nil
}
