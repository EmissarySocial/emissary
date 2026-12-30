package asnormalizer

import (
	"strconv"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/cespare/xxhash/v2"
)

// Stamp writes the metadata that is derived from a document's own contents: its category, its
// hashed ID, and the document it responds to. It leaves every other metadata field alone.
func Stamp(document *streams.Document) {

	document.Metadata.DocumentCategory = streams.DocumentCategory(document.Type())
	document.Metadata.HashedID = HashedID(document.ID())

	// Response COUNTS are not computed here, or anywhere else: this records only which
	// document this one responds to, and how.
	document.Metadata.RelationType, document.Metadata.RelationHref = calcRelationType(*document)
}

// HashedID returns the short identifier that names a document's elements on a page. It depends
// on the document's ID alone, so it can be computed for a document that was never stamped.
func HashedID(documentID string) string {
	return strconv.FormatUint(xxhash.Sum64String(documentID), 32)
}

// calcRelationType returns the kind of response that a document is, and the ID of the
// document it responds to. Both are empty for a document that responds to nothing.
func calcRelationType(document streams.Document) (string, string) {

	// A reaction responds to its object
	switch documentType := document.Type(); documentType {

	case vocab.ActivityTypeAnnounce,
		vocab.ActivityTypeLike,
		vocab.ActivityTypeDislike:

		return documentType, document.Object().ID()
	}

	// RULE: Only an object can be a reply. A Create that wraps one would count the reply twice.
	if !document.IsObject() {
		return "", ""
	}

	// An object responds to the document it replies to
	if inReplyTo := document.InReplyTo(); inReplyTo.NotNil() {
		return vocab.RelationTypeReply, inReplyTo.String()
	}

	// Speak only when spoken to
	return "", ""
}
