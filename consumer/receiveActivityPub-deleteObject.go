package consumer

import (
	"context"

	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
	"github.com/rs/zerolog/log"
)

// deleteObjectNote is the journal note on every record a deleted object removes
const deleteObjectNote = "Remote object deleted"

// ReceiveActivityPubDeleteObject removes what this Domain stores about a remote object that its author
// deleted: its cached copies, news items, Collection items, and Notifications.
func ReceiveActivityPubDeleteObject(factory *service.Factory, session data.Session, args mapof.Any, finalAttempt bool) queue.Result {

	const location = "consumer.ReceiveActivityPubDeleteObject"

	// Collect arguments
	actorID := args.GetString("actorId")
	objectID := args.GetString("objectId")

	if (actorID == "") || (objectID == "") {
		return queue.Failure(derp.Internal(location, "Missing 'actorId' or 'objectId' argument", objectID))
	}

	// A verified Delete removes only what its signer owns
	if args.GetBool("verified") {

		owned, err := isOwnedBy(session.Context(), factory, objectID, actorID)

		if err != nil {
			return queue.Error(derp.Wrap(err, location, "Checking ownership", objectID))
		}

		if !owned {
			log.Debug().Str("loc", location).Str("objectId", objectID).Msg("Signer does not own the object; keeping it")
			return queue.Success()
		}

		return removeObjectResult(factory, session, objectID)
	}

	// RULE: An unverified Delete removes nothing until the object's own server says it is gone
	holders, err := factory.ActivityStream().CacheHolders(session, objectID)

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Finding cached copies", objectID))
	}

	client, err := deleteOriginClient(factory, session, holders, actorID)

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Choosing a client", objectID))
	}

	gone, err := isGoneAtOrigin(client, objectID, false)

	if err != nil {
		return originRetryResult(derp.Wrap(err, location, "Asking origin", objectID), finalAttempt)
	}

	if !gone {
		log.Debug().Str("loc", location).Str("objectId", objectID).Msg("Origin still serves the object; keeping it")
		return queue.Success()
	}

	return removeObjectResult(factory, session, objectID)
}

// removeObjectResult removes an object and returns the task's result
func removeObjectResult(factory *service.Factory, session data.Session, objectID string) queue.Result {

	const location = "consumer.removeObjectResult"

	if err := removeObject(factory, session, objectID); err != nil {
		return queue.Error(derp.Wrap(err, location, "Removing object", objectID))
	}

	// Gone, but not forgotten. Well, forgotten.
	return queue.Success()
}

// removeObject deletes every record that names a remote object. A Stream's announce of it stays,
// because the Stream's own inbox removes it and tells the Stream's followers.
func removeObject(factory *service.Factory, session data.Session, objectID string) error {

	const location = "consumer.removeObject"

	if err := factory.NewsFeed().DeleteByURL(session, objectID, deleteObjectNote); err != nil {
		return derp.Wrap(err, location, "Deleting news items", objectID)
	}

	if err := factory.CollectionItem().HardDeleteByURI(session, objectID); err != nil {
		return derp.Wrap(err, location, "Deleting Collection items", objectID)
	}

	if err := factory.Notification().DeleteAllByObjectURL(session, objectID, deleteObjectNote); err != nil {
		return derp.Wrap(err, location, "Deleting Notifications", objectID)
	}

	// Drop the cached copy, and every private copy of it
	if err := factory.ActivityStream().Delete(objectID); err != nil {
		return derp.Wrap(err, location, "Deleting cached copies", objectID)
	}

	return nil
}

// isOwnedBy returns TRUE if a signer may delete an object: the object shares the signer's origin, and
// no cached copy names an author or actor other than the signer
// TODO: This should probably be defined in a lower-level service (ActivityStream?)
func isOwnedBy(ctx context.Context, factory *service.Factory, objectID string, signerID string) (bool, error) {

	const location = "consumer.isOwnedBy"

	// RULE: An actor deletes only what its own server published
	if uri.NotSameOrigin(signerID, objectID) {
		return false, nil
	}

	copies, err := factory.ActivityStream().CachedCopies(ctx, objectID)

	if err != nil {
		return false, derp.Wrap(err, location, "Loading cached copies", objectID)
	}

	// RULE: A copy that names its authors must name the signer, so one account cannot delete
	// another's post on the same server
	for _, cached := range copies {

		// The cached copy has no client, so reading it makes no request
		document := streams.NewDocument(cached.Object)

		if authors := documentAuthors(document); (len(authors) > 0) && !authors.Contains(signerID) {
			return false, nil
		}
	}

	return true, nil
}

// documentAuthors returns the IDs that a document names as its authors, and its actor
func documentAuthors(document streams.Document) sliceof.String {

	result := sliceof.NewString()

	for author := range document.AttributedTo().Range() {
		if authorID := author.ID(); authorID != "" {
			result = append(result, authorID)
		}
	}

	if actorID := document.ActorID(); actorID != "" {
		result = append(result, actorID)
	}

	return result
}
