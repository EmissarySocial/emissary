package upgrades

import (
	"context"
	"fmt"
	"net/url"

	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Version45 turns off search indexing for every hidden User, and records which local User or Stream
// each local SearchResult describes.  It only fills empty values, so it is safe to run more than once.
func Version45(ctx context.Context, session *mongo.Database) error {

	const location = "queries.upgrades.Version45"

	fmt.Println("... Version 45")

	// RULE: A hidden profile is never indexed, which User.Save now enforces on every save
	hidden, err := session.Collection("User").UpdateMany(
		ctx,
		bson.M{"isPublic": false, "isIndexable": true},
		bson.M{"$set": bson.M{"isIndexable": false}},
	)

	if err != nil {
		return derp.Wrap(err, location, "Turning off indexing for hidden Users")
	}

	// Find each local SearchResult that does not yet name its object
	cursor, err := session.Collection("SearchResult").Find(
		ctx,
		bson.M{
			"local":    true,
			"objectId": bson.M{"$in": bson.A{nil, primitive.NilObjectID}},
		},
		options.Find().SetProjection(bson.M{"_id": 1, "url": 1, "sourceDomain": 1}),
	)

	if err != nil {
		return derp.Wrap(err, location, "Finding local SearchResults")
	}

	defer func() { _ = cursor.Close(context.WithoutCancel(ctx)) }()

	matched := 0
	unmatched := 0

	for cursor.Next(ctx) {

		record := version45SearchResult{}

		if err := cursor.Decode(&record); err != nil {
			return derp.Wrap(err, location, "Decoding SearchResult")
		}

		update := bson.M{}

		// Fill the source hostname from the record's own URL
		if record.SourceDomain == "" {
			if hostname := version45Hostname(record.URL); hostname != "" {
				update["sourceDomain"] = hostname
			}
		}

		// Name the User or Stream that the record describes
		objectID, ownerID, err := version45Object(ctx, session, record.URL)

		if err != nil {
			return derp.Wrap(err, location, "Matching SearchResult", record.SearchResultID)
		}

		if objectID.IsZero() {
			unmatched++
		} else {
			update["objectId"] = objectID
			update["ownerId"] = ownerID
			matched++
		}

		if len(update) == 0 {
			continue
		}

		if _, err := session.Collection("SearchResult").UpdateOne(ctx, bson.M{"_id": record.SearchResultID}, bson.M{"$set": update}); err != nil {
			return derp.Wrap(err, location, "Updating SearchResult", record.SearchResultID)
		}
	}

	if err := cursor.Err(); err != nil {
		return derp.Wrap(err, location, "Reading SearchResults")
	}

	fmt.Println("...... hid " + fmt.Sprint(modifiedCount(hidden)) + " users from search, matched " + fmt.Sprint(matched) + " search results, and left " + fmt.Sprint(unmatched) + " for the next rebuild to remove")

	return nil
}

// version45SearchResult is the part of a SearchResult that Version45 reads
type version45SearchResult struct {
	SearchResultID primitive.ObjectID `bson:"_id"`
	URL            string             `bson:"url"`
	SourceDomain   string             `bson:"sourceDomain"`
}

// version45Object returns the ID and owner of the local User or Stream published at the provided
// URL, or zero IDs when neither exists
func version45Object(ctx context.Context, session *mongo.Database, objectURL string) (primitive.ObjectID, primitive.ObjectID, error) {

	// RULE: An empty URL would match every User and Stream that has none
	if objectURL == "" {
		return primitive.NilObjectID, primitive.NilObjectID, nil
	}

	// A User owns its own profile
	user := struct {
		UserID primitive.ObjectID `bson:"_id"`
	}{}

	err := session.Collection("User").FindOne(ctx, bson.M{"profileUrl": objectURL}, options.FindOne().SetProjection(bson.M{"_id": 1})).Decode(&user)

	if err == nil {
		return user.UserID, user.UserID, nil
	}

	if err != mongo.ErrNoDocuments {
		return primitive.NilObjectID, primitive.NilObjectID, derp.Wrap(err, "queries.upgrades.version45Object", "Loading User")
	}

	// A Stream is owned by its author
	stream := struct {
		StreamID     primitive.ObjectID `bson:"_id"`
		AttributedTo struct {
			UserID primitive.ObjectID `bson:"userId"`
		} `bson:"attributedTo"`
	}{}

	err = session.Collection("Stream").FindOne(ctx, bson.M{"url": objectURL}, options.FindOne().SetProjection(bson.M{"_id": 1, "attributedTo.userId": 1})).Decode(&stream)

	if err == nil {
		return stream.StreamID, stream.AttributedTo.UserID, nil
	}

	if err != mongo.ErrNoDocuments {
		return primitive.NilObjectID, primitive.NilObjectID, derp.Wrap(err, "queries.upgrades.version45Object", "Loading Stream")
	}

	// Nothing here publishes this URL any more
	return primitive.NilObjectID, primitive.NilObjectID, nil
}

// version45Hostname returns the hostname, without a port, of the provided URL
func version45Hostname(value string) string {

	parsed, err := url.Parse(value)

	if err != nil {
		return ""
	}

	return parsed.Hostname()
}
