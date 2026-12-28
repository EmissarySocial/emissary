package service

import (
	"context"

	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// postTypes are the ActivityStreams types that Mastodon apps show as posts
var postTypes = []string{vocab.ObjectTypeNote, vocab.ObjectTypeArticle, vocab.ObjectTypePage, vocab.ActivityTypeQuestion}

// actorTypes are the ActivityStreams types of the people and groups that write posts
var actorTypes = []string{vocab.ActorTypePerson, vocab.ActorTypeService, vocab.ActorTypeGroup, vocab.ActorTypeOrganization, vocab.ActorTypeApplication}

// QueryCachedPosts returns the newest posts in the cache that are stored for everyone, up to the limit.
// A User's private copies are never read.
func (service *ActivityStream) QueryCachedPosts(ctx context.Context, limit int64) ([]streams.Document, error) {

	const location = "service.ActivityStream.QueryCachedPosts"

	// Newest first, by the order they were cached in, so the database needs no sort of its own
	iterator, err := service.documentIterator(ctx, primitive.NilObjectID, exp.In("object.type", postTypes), option.SortDesc("_id"), option.MaxRows(limit))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying database")
	}

	defer derp.ReportFunc(iterator.Close)

	result := make([]streams.Document, 0, limit)

	for value := ascache.NewValue(); iterator.Next(&value); value = ascache.NewValue() {
		result = append(result, value.AsDocument())
	}

	if err := iterator.Error(); err != nil {
		return nil, derp.Wrap(err, location, "Reading results")
	}

	// Hot off the press
	return result, nil
}

// QueryIndexable reports, for each cached profile at the provided URLs, whether it allows search indexing.
// A profile that is not cached is left out, and one that does not say counts as FALSE.
func (service *ActivityStream) QueryIndexable(ctx context.Context, actorURLs []string) (map[string]bool, error) {

	const location = "service.ActivityStream.QueryIndexable"

	result := make(map[string]bool, len(actorURLs))

	if len(actorURLs) == 0 {
		return result, nil
	}

	// Read the cached profiles at these URLs
	criteria := exp.In("urls", actorURLs).AndIn("object.type", actorTypes)
	iterator, err := service.documentIterator(ctx, primitive.NilObjectID, criteria)

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying database")
	}

	defer derp.ReportFunc(iterator.Close)

	// A profile can be cached under several URLs, so list it under each one
	for value := ascache.NewValue(); iterator.Next(&value); value = ascache.NewValue() {

		// RULE: Only an explicit TRUE counts as consent (FEP-5feb)
		indexable, _ := value.Object[vocab.PropertyTootIndexable].(bool)

		for _, url := range value.URLs {
			result[url] = indexable
		}
	}

	if err := iterator.Error(); err != nil {
		return nil, derp.Wrap(err, location, "Reading results")
	}

	// Ask, and you shall receive
	return result, nil
}
