package service

import (
	"context"

	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// QueryByURLs returns the cached documents at the provided URLs that the User may read, keyed by URL.
// It reads only the cache, so a URL that is not cached is left out.
func (service *ActivityStream) QueryByURLs(ctx context.Context, userID primitive.ObjectID, urls []string) (map[string]streams.Document, error) {

	const location = "service.ActivityStream.QueryByURLs"

	result := make(map[string]streams.Document, len(urls))

	if len(urls) == 0 {
		return result, nil
	}

	// RULE: Only documents stored for everyone, and this User's own private copies, are read
	iterator, err := service.documentIterator(ctx, userID, exp.In("urls", urls))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying database")
	}

	defer derp.ReportFunc(iterator.Close)

	// A document can be cached under several URLs, so list it under each one
	for value := ascache.NewValue(); iterator.Next(&value); value = ascache.NewValue() {
		for _, url := range value.URLs {
			result[url] = value.AsDocument()
		}
	}

	if err := iterator.Error(); err != nil {
		return nil, derp.Wrap(err, location, "Reading results")
	}

	// Gotta cache 'em all
	return result, nil
}
