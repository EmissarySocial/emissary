package queries

import (
	"context"

	"github.com/EmissarySocial/emissary/queries/sync"
	"github.com/benpate/data"
	"github.com/benpate/derp"
)

// DeduplicateEncryptionKeys leaves each actor one live EncryptionKey for each algorithm, the
// oldest, and builds the unique index that keeps it so.  It returns the number of keys removed.
func DeduplicateEncryptionKeys(ctx context.Context, collection data.Collection) (int, error) {

	const location = "queries.DeduplicateEncryptionKeys"

	// Guarantee that we're using MongoDB
	mongo := mongoCollection(collection)

	if mongo == nil {
		return 0, derp.Internal(location, "Collection is not a MongoDB collection")
	}

	count, err := sync.DeduplicateEncryptionKeys(ctx, mongo.Database())

	if err != nil {
		return count, derp.Wrap(err, location, "Removing duplicate EncryptionKeys")
	}

	return count, nil
}
