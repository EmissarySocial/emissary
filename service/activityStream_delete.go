package service

import (
	"context"

	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TaskReceiveDeleteAccount is the queue task that removes what this Domain stores about a deleted account
const TaskReceiveDeleteAccount = "ReceiveActivityPub-DeleteAccount"

// TaskReceiveDeleteObject is the queue task that removes what this Domain stores about a deleted object
const TaskReceiveDeleteObject = "ReceiveActivityPub-DeleteObject"

// cachedCopiesMax caps how many cached copies of one URL are read: one for everyone, and one per local actor
const cachedCopiesMax = 256

// CachedCopies returns every cached copy of a URL, for every actor on the server, without fetching
// anything. Each copy holds only its actorId and its object's attributedTo and actor.
func (service *ActivityStream) CachedCopies(ctx context.Context, url string) ([]ascache.Value, error) {

	const location = "service.ActivityStream.CachedCopies"

	// RULE: An empty URL names no document
	if url == "" {
		return make([]ascache.Value, 0), nil
	}

	collection, err := service.collection(ctx)

	if err != nil {
		return nil, derp.Wrap(err, location, "Connecting to database")
	}

	// The projection keeps a large document's body out of memory
	result := make([]ascache.Value, 0, 1)
	fields := option.Fields("actorId", "object.attributedTo", "object.actor")

	if err := collection.Query(&result, exp.Equal("urls", url), fields, option.MaxRows(cachedCopiesMax)); err != nil {
		return nil, derp.Wrap(err, location, "Querying cached copies", url)
	}

	return result, nil
}

// CacheHolders returns who keeps a cached copy of a URL that this Domain may act for: the zero ID for
// the copy stored for everyone, and the ID of each User on this Domain that keeps a private copy.
func (service *ActivityStream) CacheHolders(session data.Session, url string) ([]primitive.ObjectID, error) {

	const location = "service.ActivityStream.CacheHolders"

	copies, err := service.CachedCopies(session.Context(), url)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading cached copies", url)
	}

	// Separate the copy stored for everyone from the private copies
	result := make([]primitive.ObjectID, 0, len(copies))
	privateHolders := make([]primitive.ObjectID, 0, len(copies))

	for _, cached := range copies {

		if cached.ActorID.IsZero() {
			result = append(result, primitive.NilObjectID)
			continue
		}

		privateHolders = append(privateHolders, cached.ActorID)
	}

	// RULE: The cache is shared by every Domain on the server, so a private copy counts only
	// when its actor is a User on this Domain
	localHolders, err := service.userService.ExistingIDs(session, privateHolders)

	if err != nil {
		return nil, derp.Wrap(err, location, "Finding the Users on this Domain", url)
	}

	// The unique index allows one copy per actor, so no holder repeats
	return append(result, localHolders...), nil
}
