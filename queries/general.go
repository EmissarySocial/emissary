package queries

import (
	"context"

	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson"
)

// RawUpdate applies a raw MongoDB update to every record matching the provided criteria
func RawUpdate(ctx context.Context, collection data.Collection, criteria exp.Expression, update bson.M) error {

	// Guarantee that we're using MongoDB
	mongo := mongoCollection(collection)

	if mongo == nil {
		return derp.Internal("queries.RawUpdate", "Collection is not a MongoDB collection")
	}

	// Update the database
	if _, err := mongo.UpdateMany(ctx, mongodb.ExpressionToBSON(criteria), update); err != nil {
		// The error names the collection only, because the criteria and the update can hold a secret
		return derp.Wrap(err, "queries.RawUpdate", "Updating records", mongo.Name())
	}

	// Silence is golden.
	return nil
}
