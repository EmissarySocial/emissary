package upgrades

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// version47Row is the part of an Inbox record that Version47 reads
type version47Row struct {
	InboxActivityID primitive.ObjectID `bson:"_id"`
	UserID          primitive.ObjectID `bson:"userId"`
	ActorID         string             `bson:"actorId"`
	ActivityType    string             `bson:"activityType"`
	ObjectID        string             `bson:"objectId"`
	MediaType       string             `bson:"mediaType"`
	RawActivity     mapof.Any          `bson:"rawActivity"`
}

// Version47 marks each Inbox record as a direct message or not. It is safe to run more than
// once, because it reads only records that have no mark.
func Version47(ctx context.Context, session *mongo.Database) error {

	const location = "queries.upgrades.Version47"

	fmt.Println("... Version 47")

	inbox := session.Collection("Inbox")

	// A public activity is not a direct message
	filter := bson.M{"isDirect": bson.M{"$exists": false}, "isPublic": true}

	if _, err := inbox.UpdateMany(ctx, filter, bson.M{"$set": bson.M{"isDirect": false}}); err != nil {
		return derp.Wrap(err, location, "Marking public activities")
	}

	// RULE: Messages are marked first, because every other activity follows the message it acts on
	messages := bson.M{"$in": bson.A{vocab.ActivityTypeCreate, vocab.ActivityTypeUpdate}}

	if err := version47Mark(ctx, session, bson.M{"activityType": messages}); err != nil {
		return derp.Wrap(err, location, "Marking messages")
	}

	if err := version47Mark(ctx, session, bson.M{"activityType": bson.M{"$nin": messages["$in"]}}); err != nil {
		return derp.Wrap(err, location, "Marking other activities")
	}

	return nil
}

// version47Mark marks every unmarked Inbox record that matches the filter, oldest first
func version47Mark(ctx context.Context, session *mongo.Database, filter bson.M) error {

	const location = "queries.upgrades.version47Mark"

	inbox := session.Collection("Inbox")
	filter["isDirect"] = bson.M{"$exists": false}

	cursor, err := inbox.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))

	if err != nil {
		return derp.Wrap(err, location, "Finding unmarked activities")
	}

	defer func() { _ = cursor.Close(ctx) }()

	count := 0

	for cursor.Next(ctx) {

		row := version47Row{}

		if err := cursor.Decode(&row); err != nil {
			return derp.Wrap(err, location, "Reading activity")
		}

		update := bson.M{"isDirect": version47IsDirect(ctx, inbox, row)}

		if _, err := inbox.UpdateByID(ctx, row.InboxActivityID, bson.M{"$set": update}); err != nil {
			return derp.Wrap(err, location, "Marking activity", row.InboxActivityID)
		}

		count++
	}

	if err := cursor.Err(); err != nil {
		return derp.Wrap(err, location, "Reading activities")
	}

	fmt.Println("...... marked " + fmt.Sprint(count) + " activities")

	return nil
}

// version47IsDirect applies the rule that service.Inbox applies to a new activity
func version47IsDirect(ctx context.Context, inbox *mongo.Collection, row version47Row) bool {

	if row.MediaType == vocab.MediaTypeMLS {
		return true
	}

	// The stored activity has no client, so reading it makes no request
	activity := streams.NewDocument(row.RawActivity)
	isUser := version47IsUser(row.UserID)

	switch row.ActivityType {

	case vocab.ActivityTypeCreate, vocab.ActivityTypeUpdate:

		// RULE: The followers URL is not known here. A followers collection has no Mention tag, so the rule still refuses it.
		return streams.IsDirectMessage(activity, activity.Object(), version47UserURL(activity, isUser), "")
	}

	// Any other activity follows the message it acts on, or is direct when it names the User
	if row.ObjectID != "" {

		target := bson.M{
			"userId":   row.UserID,
			"isDirect": true,
			"$or":      bson.A{bson.M{"objectId": row.ObjectID}, bson.M{"activityId": row.ObjectID}},
		}

		if count, err := inbox.CountDocuments(ctx, target, options.Count().SetLimit(1)); (err == nil) && (count > 0) {
			return true
		}
	}

	return slices.ContainsFunc(streams.DirectAudience(activity, streams.NilDocument()), isUser)
}

// version47UserURL returns the URL that a stored activity uses for its row's User, as its actor or
// as an addressee, or "" when it names them in neither place.
func version47UserURL(activity streams.Document, isUser func(string) bool) string {

	if actorID := activity.ActorID(); isUser(actorID) {
		return actorID
	}

	for _, address := range streams.DirectAudience(activity, activity.Object()) {
		if isUser(address) {
			return address
		}
	}

	return ""
}

// version47IsUser returns a function that reports whether a URL is the actor URL of the provided User
func version47IsUser(userID primitive.ObjectID) func(string) bool {

	suffix := "/@" + userID.Hex()

	return func(url string) bool {
		return strings.HasSuffix(url, suffix)
	}
}
