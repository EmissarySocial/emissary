package asnormalizer

import (
	"strings"
	"time"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
)

// propertyLikes is the "likes" property, which hannibal's vocabulary does not name.
const propertyLikes = "likes"

// Object normalizes a regular document (Article, Note, etc)
func Object(rootClient streams.Client, document streams.Document) map[string]any {

	const location = "tools.asnormalizer.Object"

	actual := document.UnwrapActivity()

	// This function is for Articles, Notes, etc.
	// If the actual document is not an object then
	// it must be normalized by someone else.
	if actual.NotObject() {
		return nil
	}

	actual = unwrapEmptyPages(actual)

	// RULE: A wrapper speaks only for objects on its own host.  A foreign object is kept as a
	// reference, so that a reader loads the copy its own host serves. (BUG-223)
	if isForeignObject(document, actual) {
		return Reference(document, actual)
	}

	// Special case for Tombstone documents
	if actual.Type() == vocab.ObjectTypeTombstone {
		return Tombstone(rootClient, actual)
	}

	actorID := first(actual.ActorID(), document.ActorID())

	result := map[string]any{
		vocab.PropertyType:         actual.Type(),
		vocab.PropertyID:           actual.ID(),
		vocab.PropertyURL:          actual.URLOrID(),
		vocab.PropertyActor:        actorID,
		vocab.PropertyAttributedTo: first(actual.AttributedTo().ID(), actorID),
		vocab.PropertyInReplyTo:    actual.InReplyTo().ID(),
		vocab.PropertyReplies:      actual.Replies().ID(),
		vocab.PropertyName:         actual.Name(),
		vocab.PropertyContext:      first(Context(actual), Context(document)), // The post's own context, else its wrapper's
		vocab.PropertySummary:      actual.Summary(),
		vocab.PropertyContent:      actual.Content(),
		vocab.PropertyPublished:    first(actual.Published(), time.Now()),
		vocab.PropertyTag:          Tags(actual.Tag()),
	}

	// Keep the edit time, and how many likes and shares the post has, when the origin reports them.
	// Totals are stored as int64 because hannibal reads back a 32-bit integer from the database as zero.
	if updated := actual.Updated(); !updated.IsZero() {
		result[vocab.PropertyUpdated] = updated
	}

	if likes := actual.Get(propertyLikes).TotalItems(); likes > 0 {
		result[propertyLikes] = map[string]any{vocab.PropertyTotalItems: int64(likes)}
	}

	if shares := actual.Shares().TotalItems(); shares > 0 {
		result[vocab.PropertyShares] = map[string]any{vocab.PropertyTotalItems: int64(shares)}
	}

	// Expand the "AttributedTo" actor
	followersURL := ""

	if attributedToID := actual.AttributedTo().ID(); attributedToID != "" && rootClient != nil {

		// RULE: An author that cannot be loaded keeps the ID set above, so the post never loses its author
		if attributedTo, err := rootClient.Load(attributedToID); err != nil {
			derp.Report(derp.Wrap(err, location, "Loading attributedTo actor", attributedToID))
		} else {
			followersURL = attributedTo.Followers().ID()
			result[vocab.PropertyAttributedTo] = ActorSummary(attributedTo)
		}
	}

	// Keep who the post is for, as one word, so the recipients themselves are not stored
	if visibility := Visibility(actual, followersURL); visibility != "" {
		result[propertyVisibility] = visibility
	}

	// Normalize Attachments
	if attachments := actual.Attachment(); attachments.NotNil() {

		// The widest image attachment is the post's image. Each is measured on its own,
		// because a list position also reaches the attachments after it, videos included.
		widest, found := streams.NilDocument(), false

		for attachment := attachments; attachment.NotNil(); attachment = attachment.Tail() {
			if head := attachment.Head(); strings.HasPrefix(head.MediaType(), "image") && (!found || head.Width() > widest.Width()) {
				widest, found = head, true
			}
		}

		if found {
			result[vocab.PropertyImage] = AttachmentAsImage(widest)
		}

		result[vocab.PropertyAttachment] = Attachment(attachments)
	}

	if image := actual.Image(); image.NotNil() {
		result[vocab.PropertyImage] = Image(image)
	}

	if icon := actual.Icon(); icon.NotNil() {
		result[vocab.PropertyIcon] = Image(icon)
	}

	return result
}

// unwrapEmptyPages replaces a content-less Page wrapper with the Note it contains
func unwrapEmptyPages(activity streams.Document) streams.Document {

	if activity.Type() != vocab.ObjectTypePage {
		return activity
	}

	if activity.Content() != "" {
		return activity
	}

	object := activity.Object()

	if object.IsNil() {
		return activity
	}

	if object.Type() != vocab.ObjectTypeNote {
		return activity
	}

	return object
}
