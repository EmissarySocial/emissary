package upgrades

import (
	"context"
	"fmt"

	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// Version46 moves the content warning that Mastodon apps stored in a post's label into its summary,
// and marks the post sensitive.  It is safe to run more than once, because a moved post has no label.
func Version46(ctx context.Context, session *mongo.Database) error {

	const location = "queries.upgrades.Version46"

	fmt.Println("... Version 46")

	// RULE: Only these Templates hold a warning in their label, because only the Mastodon API writes it
	filter := bson.M{
		"templateId": bson.M{"$in": bson.A{"outbox-message", "outbox-reply"}},
		"label":      bson.M{"$nin": bson.A{"", nil}},
		"summary":    bson.M{"$in": bson.A{"", nil}},
	}

	// RULE: The content fingerprint is cleared, so moving the warning is not dated as an edit
	update := bson.A{
		bson.M{"$set": bson.M{"summary": "$label", "sensitive": true}},
		bson.M{"$unset": bson.A{"label", "contentFingerprint"}},
	}

	result, err := session.Collection("Stream").UpdateMany(ctx, filter, update)

	if err != nil {
		return derp.Wrap(err, location, "Moving content warnings")
	}

	fmt.Println("...... moved " + fmt.Sprint(modifiedCount(result)) + " content warnings")

	return nil
}
