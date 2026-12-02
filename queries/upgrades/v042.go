package upgrades

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// version42Algorithm is the algorithm of every EncryptionKey written before keys named theirs
const version42Algorithm = "RSA"

// version42BatchSize is the number of actors that one update covers
const version42BatchSize = 500

// Version42 names the algorithm, RSA, on every EncryptionKey that has none.  It is safe to run
// more than once.
func Version42(ctx context.Context, session *mongo.Database) error {

	const location = "queries.upgrades.Version42"

	fmt.Println("... Version 42")

	collection := session.Collection("EncryptionKey")

	// RULE: The older key wins.  A server that looked for an actor's RSA key before this slot ran
	// found none and made another, which no other server has ever seen.
	removed, err := version42RemoveReplacements(ctx, collection)

	if err != nil {
		return derp.Wrap(err, location, "Removing keys made beside an unnamed one")
	}

	// A missing property matches nil, and deleted rows are named too
	unnamed := bson.M{"algorithm": bson.M{"$in": bson.A{nil, ""}}}
	update := bson.M{"$set": bson.M{"algorithm": version42Algorithm}}

	result, err := collection.UpdateMany(ctx, unnamed, update)

	if err != nil {
		return derp.Wrap(err, location, "Naming the algorithm of EncryptionKeys")
	}

	fmt.Println("...... named " + fmt.Sprint(result.ModifiedCount) + " keys, and removed " + fmt.Sprint(removed))

	// A key by any other name
	return nil
}

// version42RemoveReplacements soft-deletes every live RSA key whose actor also has a live key
// that names no algorithm, and returns the number of keys removed
func version42RemoveReplacements(ctx context.Context, collection *mongo.Collection) (int64, error) {

	const location = "queries.upgrades.version42RemoveReplacements"

	// Collect the actors whose key names no algorithm
	unnamed := bson.M{
		"algorithm":  bson.M{"$in": bson.A{nil, ""}},
		"deleteDate": 0,
	}

	cursor, err := collection.Find(ctx, unnamed, options.Find().SetProjection(bson.M{"parentId": 1}))

	if err != nil {
		return 0, derp.Wrap(err, location, "Finding unnamed EncryptionKeys")
	}

	rows := make([]struct {
		ParentID primitive.ObjectID `bson:"parentId"`
	}, 0)

	if err := cursor.All(ctx, &rows); err != nil {
		return 0, derp.Wrap(err, location, "Reading unnamed EncryptionKeys")
	}

	parentIDs := make([]primitive.ObjectID, 0, len(rows))

	for _, row := range rows {
		parentIDs = append(parentIDs, row.ParentID)
	}

	// An ObjectID belongs to one actor, so the parent's type is not needed to tell them apart
	update := bson.M{"$set": bson.M{"deleteDate": time.Now().UnixMilli()}}
	removed := int64(0)

	for batch := range slices.Chunk(parentIDs, version42BatchSize) {

		replacements := bson.M{
			"parentId":   bson.M{"$in": batch},
			"algorithm":  version42Algorithm,
			"deleteDate": 0,
		}

		result, err := collection.UpdateMany(ctx, replacements, update)

		if err != nil {
			return removed, derp.Wrap(err, location, "Removing replacement EncryptionKeys")
		}

		removed += result.ModifiedCount
	}

	return removed, nil
}
