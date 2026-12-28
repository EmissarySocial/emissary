package upgrades

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// insertVersion47Activity stores one raw Inbox record, as it was stored before Version47
func insertVersion47Activity(t *testing.T, database *mongo.Database, record bson.M) primitive.ObjectID {

	t.Helper()

	inboxActivityID := primitive.NewObjectID()
	record["_id"] = inboxActivityID

	_, err := database.Collection("Inbox").InsertOne(context.Background(), record)
	require.NoError(t, err)

	return inboxActivityID
}

// loadVersion47Activity reads one Inbox record back as a plain map
func loadVersion47Activity(t *testing.T, database *mongo.Database, inboxActivityID primitive.ObjectID) bson.M {

	t.Helper()

	result := bson.M{}
	err := database.Collection("Inbox").FindOne(context.Background(), bson.M{"_id": inboxActivityID}).Decode(&result)
	require.NoError(t, err)

	return result
}

// TestVersion47 confirms that stored activities are marked by the same rule as new ones, that a
// message is direct whatever context it names, and that a second run makes no change
func TestVersion47(t *testing.T) {

	database := newUpgradeTestDatabase(t)
	ctx := context.Background()

	userID := primitive.NewObjectID()
	me := "https://example.com/@" + userID.Hex()
	bob := "https://remote.social/users/bob"
	dan := "https://other.social/users/dan"
	contextKey := me + "/pub/collections/" + primitive.NewObjectID().Hex()

	mention := func(href string) bson.M { return bson.M{"type": "Mention", "href": href} }

	public := insertVersion47Activity(t, database, bson.M{"userId": userID, "actorId": bob, "activityType": "Create", "isPublic": true})

	direct := insertVersion47Activity(t, database, bson.M{"userId": userID, "actorId": bob, "activityType": "Create", "objectId": "https://remote.social/notes/1", "isPublic": false,
		"rawActivity": bson.M{"type": "Create", "actor": bob, "object": bson.M{"type": "Note", "to": bson.A{me}, "tag": bson.A{mention(me)}}}})

	followersOnly := insertVersion47Activity(t, database, bson.M{"userId": userID, "actorId": bob, "activityType": "Create", "isPublic": false,
		"rawActivity": bson.M{"type": "Create", "actor": bob, "object": bson.M{"type": "Note", "to": bson.A{bob + "/followers"}, "cc": bson.A{me}, "tag": bson.A{mention(me)}}}})

	encrypted := insertVersion47Activity(t, database, bson.M{"userId": userID, "actorId": bob, "activityType": "Create", "isPublic": false, "mediaType": "message/mls",
		"rawActivity": bson.M{"type": "Create", "actor": bob, "to": bson.A{me, dan}}})

	like := insertVersion47Activity(t, database, bson.M{"userId": userID, "actorId": bob, "activityType": "Like", "objectId": "https://remote.social/notes/1", "isPublic": false,
		"rawActivity": bson.M{"type": "Like", "actor": bob, "object": "https://remote.social/notes/1"}})

	sent := insertVersion47Activity(t, database, bson.M{"userId": userID, "actorId": me, "activityType": "Create", "context": contextKey, "isPublic": false,
		"rawActivity": bson.M{"type": "Create", "actor": me, "object": bson.M{"type": "Note", "to": bson.A{me, bob}, "tag": bson.A{mention(me), mention(bob)}, "context": contextKey}}})

	injected := insertVersion47Activity(t, database, bson.M{"userId": userID, "actorId": dan, "activityType": "Create", "context": contextKey, "isPublic": false,
		"rawActivity": bson.M{"type": "Create", "actor": dan, "object": bson.M{"type": "Note", "to": bson.A{me}, "context": contextKey}}})

	for range 2 {

		require.NoError(t, Version47(ctx, database))

		require.Equal(t, false, loadVersion47Activity(t, database, public)["isDirect"])
		require.Equal(t, true, loadVersion47Activity(t, database, direct)["isDirect"])
		require.Equal(t, false, loadVersion47Activity(t, database, followersOnly)["isDirect"])
		require.Equal(t, true, loadVersion47Activity(t, database, encrypted)["isDirect"])
		require.Equal(t, true, loadVersion47Activity(t, database, like)["isDirect"], "a reaction follows the message it names")

		// A message is direct whoever sent it and whatever context it names
		require.Equal(t, true, loadVersion47Activity(t, database, sent)["isDirect"])
		require.Equal(t, true, loadVersion47Activity(t, database, injected)["isDirect"])
	}
}
