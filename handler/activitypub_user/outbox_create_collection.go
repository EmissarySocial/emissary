package activitypub_user

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
)

// init registers the handler for outbound Create/OrderedCollection activities
func init() {
	outboxRouter.Add(vocab.ActivityTypeCreate, vocab.CoreTypeOrderedCollection, outbox_CreateOrderedCollection)
}

// outbox_CreateOrderedCollection creates a new Collection from the User's outbox
func outbox_CreateOrderedCollection(context Context, activity streams.Document) error {

	const location = "handler.activitypub_user.outbox_CreateOrderedCollection"

	// Find the ActivityStream's Document
	document := activity.Object()

	// Create a new Object using the incoming ActivityStream Document
	collectionService := context.factory.Collection()
	collection := model.NewCollection()
	collection.UserID = context.user.UserID
	collection.CollectionType = model.CollectionTypeContext // With no parent, this is a context of direct messages
	collection.Read = document.Recipients()
	collection.Write = document.Recipients()

	// Save the new Object to the database
	if err := collectionService.Save(context.session, &collection, "Created via ActivityPub Outbox"); err != nil {
		return derp.Wrap(err, location, "Saving collection", collection)
	}

	// RULE: Unlike a KeyPackage, a Collection is NOT pushed through the outbox via
	// putActivityIntoOutbox.  A Collection is a pull resource:
	// it is served from GetCollection at /pub/collections/{id} and read access is gated by
	// its To/Cc participant lists (see canViewCollection).
	// Participants fetch it on demand; it is not federated as a standalone activity.

	// Write the response to the client
	return respondCreated(context, collectionService.ActivityPubURL(collection.UserID, collection.CollectionID))
}
