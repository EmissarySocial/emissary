package ascache

import (
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/convert"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// VisibleTo returns the criteria that every query on the "Document" collection includes: the
// documents stored for everyone, which have a zero actorId, and the private copies of the actor
// provided. A row with no actorId matches neither, and is read by no one.
func VisibleTo(actorID primitive.ObjectID) exp.Expression {

	if actorID.IsZero() {
		return ownedBy(actorID)
	}

	return exp.In("actorId", []primitive.ObjectID{primitive.NilObjectID, actorID})
}

// ownedBy returns the criteria for the rows that one save replaces: the copy stored for everyone
// when the actor is zero, or else that actor's private copy alone.
func ownedBy(actorID primitive.ObjectID) exp.Expression {
	return exp.Equal("actorId", actorID)
}

// loadForActor loads the Value for a URL that this client's actor may read
func (client *Client) loadForActor(session data.Session, url string, value *Value) error {

	const location = "ascache.Client.loadForActor"

	if err := client.load(session, exp.Equal("urls", url).And(VisibleTo(client.actorID)), value); err != nil {
		return err
	}

	if !isLegacyPrivate(*value) {
		return nil
	}

	// RULE: A row stored for everyone that is not public is older than private copies, and is not served
	if client.actorID.IsZero() {
		return derp.NotFound(location, "Document is not public", url)
	}

	// This actor's own copy may sit beside that older row
	*value = NewValue()
	return client.load(session, exp.Equal("urls", url).And(ownedBy(client.actorID)), value)
}

// isLegacyPrivate returns TRUE for a document that is not public and is stored with no actor
func isLegacyPrivate(value Value) bool {
	return value.ActorID.IsZero() && isPrivateDocument(value.Object)
}

// isPrivateDocument returns TRUE if a document, or the object inside it, is addressed to someone
// and not to the public. A document with no addressing, as an actor or a key has none, is not private.
func isPrivateDocument(document mapof.Any) bool {

	// RULE: A reaction has no content, and its count is read from the shared cache
	switch document.GetString(vocab.PropertyType) {
	case vocab.ActivityTypeLike, vocab.ActivityTypeDislike, vocab.ActivityTypeAnnounce:
		return false
	}

	if isPrivateAddressing(document) {
		return true
	}

	// A Create or an Update is as private as the object inside it
	if object, ok := document[vocab.PropertyObject].(map[string]any); ok {
		return isPrivateAddressing(object)
	}

	if object, ok := document[vocab.PropertyObject].(mapof.Any); ok {
		return isPrivateAddressing(object)
	}

	return false
}

// isPrivateAddressing returns TRUE if a document names at least one recipient, and none is the public
func isPrivateAddressing(document map[string]any) bool {

	isAddressed := false

	for _, property := range []string{vocab.PropertyTo, vocab.PropertyCC, vocab.PropertyBTo, vocab.PropertyBCC, vocab.PropertyAudience} {

		for _, recipient := range convert.SliceOfString(document[property]) {

			if recipient == "" {
				continue
			}

			if streams.IsPublicIRI(recipient) {
				return false
			}

			isAddressed = true
		}
	}

	return isAddressed
}
