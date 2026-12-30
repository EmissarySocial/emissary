package activitypub

import (
	"net/http"

	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/validator"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// DeleteRelevance is a hannibal router.Validator that accepts, and drops, a Delete that names nothing
// this Domain stores, before its signature is checked or its key is fetched.
type DeleteRelevance struct {
	factory *service.Factory   // The Domain whose records are searched
	session data.Session       // Closed over at construction, because the validator is built per-request
	userID  primitive.ObjectID // Inbox owner, or NilObjectID for the admin-tier inboxes
}

// NewDeleteRelevance returns a DeleteRelevance bound to a Domain, a session, and an inbox-owner UserID
func NewDeleteRelevance(factory *service.Factory, session data.Session, userID primitive.ObjectID) DeleteRelevance {
	return DeleteRelevance{
		factory: factory,
		session: session,
		userID:  userID,
	}
}

// Validate returns ResultAccepted for a Delete that names no stored record, ResultInvalid when the
// records cannot be read, and ResultUnknown otherwise, so the signature check runs next.
func (v DeleteRelevance) Validate(_ *http.Request, document *streams.Document) validator.Result {

	const location = "handler.activitypub.DeleteRelevance.Validate"

	// Only a Delete is judged here
	if document.Type() != vocab.ActivityTypeDelete {
		return validator.ResultUnknown
	}

	// NILCHECK: Without a Domain, nothing can be looked up, so the signature check decides
	if v.factory == nil {
		return validator.ResultUnknown
	}

	// RULE: The Delete is not verified yet, so its object's id is read as written and never loaded,
	// or the sender could choose a URL that this server fetches
	relevant, err := v.isRelevant(document.ActorID(), document.Object().ID())

	// RULE: A Delete that cannot be checked is refused, so the sender retries it. Dropping it
	// would lose a real deletion.
	if err != nil {
		derp.Report(derp.Wrap(err, location, "Checking stored records", document.ID()))
		return validator.ResultInvalid
	}

	if !relevant {
		return validator.ResultAccepted
	}

	// Somebody here cares, so prove who sent it
	return validator.ResultUnknown
}

// isRelevant returns TRUE if this Domain stores a record that a Delete of objectID by actorID would remove
func (v DeleteRelevance) isRelevant(actorID string, objectID string) (bool, error) {

	const location = "handler.activitypub.DeleteRelevance.isRelevant"

	// A Delete that names nothing removes nothing
	if objectID == "" {
		return false, nil
	}

	// An account's Delete of itself matters to its Followers and Followings; any other Delete
	// matters to whatever names its object
	lookups := v.objectLookups()

	if actorID == objectID {
		lookups = v.accountLookups()
	}

	for _, lookup := range lookups {

		found, err := lookup.find(v.session, objectID)

		if err != nil {
			return false, derp.Wrap(err, location, "Looking up stored records", lookup.collection, objectID)
		}

		if found {
			return true, nil
		}
	}

	// Nobody here has heard of it
	return false, nil
}

// deleteLookup is one collection that a Delete can name a record in, and the lookup that finds it
type deleteLookup struct {
	collection string                                   // The collection searched, named for the coverage test
	find       func(data.Session, string) (bool, error) // Returns TRUE if the collection names the URL
}

// accountLookups returns the places that store a remote account, cheapest first
func (v DeleteRelevance) accountLookups() []deleteLookup {
	return []deleteLookup{
		{collection: "Follower", find: v.factory.Follower().HasActor},
		{collection: "Following", find: v.factory.Following().HasProfileURL},
	}
}

// objectLookups returns the places that store a remote object, cheapest first
func (v DeleteRelevance) objectLookups() []deleteLookup {
	return []deleteLookup{
		{collection: "NewsFeed", find: v.factory.NewsFeed().HasURL},
		{collection: "Notification", find: v.factory.Notification().HasObjectURL},
		{collection: "CollectionItem", find: v.factory.CollectionItem().HasURI},
		{collection: "OutboxItem", find: v.factory.Outbox2().IsAnnouncedByStream},
		{collection: "Inbox", find: v.hasDirectMessage},
		{collection: "Document", find: v.isCached},
	}
}

// hasDirectMessage returns TRUE if this inbox's User has a direct message that names the object.
// The admin-tier inboxes have no User, and so no direct messages.
func (v DeleteRelevance) hasDirectMessage(session data.Session, objectID string) (bool, error) {

	if v.userID.IsZero() {
		return false, nil
	}

	return v.factory.Inbox().HasDirectObject(session, v.userID, objectID)
}

// isCached returns TRUE if the cache holds a copy of the object for everyone, or for a User on this Domain
func (v DeleteRelevance) isCached(session data.Session, objectID string) (bool, error) {

	holders, err := v.factory.ActivityStream().CacheHolders(session, objectID)

	if err != nil {
		return false, err
	}

	return len(holders) > 0, nil
}
