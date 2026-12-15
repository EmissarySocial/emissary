package upgrades

import (
	"context"
	"fmt"

	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// Version48 types the Collection of every direct context as a Context. It is safe to run more than once.
func Version48(ctx context.Context, session *mongo.Database) error {

	const location = "queries.upgrades.Version48"

	fmt.Println("... Version 48")

	// RULE: Only the Conversations app created a Collection with no parent, and it stored no type
	filter := bson.M{
		"parentId":       bson.M{"$exists": false},
		"collectionType": bson.M{"$in": bson.A{nil, ""}},
	}

	result, err := session.Collection("Collection").UpdateMany(ctx, filter, bson.M{"$set": bson.M{"collectionType": "Context"}})

	if err != nil {
		return derp.Wrap(err, location, "Typing direct contexts")
	}

	fmt.Println("...... typed " + fmt.Sprint(modifiedCount(result)) + " direct contexts")

	return nil
}
