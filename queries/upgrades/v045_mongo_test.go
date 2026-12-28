package upgrades

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// insertVersion45Record stores one raw record in the named collection, and returns its ID
func insertVersion45Record(t *testing.T, database *mongo.Database, collection string, record bson.M) primitive.ObjectID {

	t.Helper()

	recordID := primitive.NewObjectID()
	record["_id"] = recordID

	_, err := database.Collection(collection).InsertOne(context.Background(), record)
	require.NoError(t, err)

	return recordID
}

// loadVersion45Record reads one record back as a plain map
func loadVersion45Record(t *testing.T, database *mongo.Database, collection string, recordID primitive.ObjectID) bson.M {

	t.Helper()

	result := bson.M{}
	err := database.Collection(collection).FindOne(context.Background(), bson.M{"_id": recordID}).Decode(&result)
	require.NoError(t, err)

	return result
}

// TestVersion45 confirms that hidden Users stop being indexed, that local SearchResults learn their
// object, owner, and source hostname, that remote and unmatched records are left alone, and that a
// second run changes nothing
func TestVersion45(t *testing.T) {

	database := newUpgradeTestDatabase(t)
	ctx := context.Background()

	// Users: one hidden, one public
	hiddenUser := insertVersion45Record(t, database, "User", bson.M{"isPublic": false, "isIndexable": true, "profileUrl": "https://site.social/@hidden"})
	publicUser := insertVersion45Record(t, database, "User", bson.M{"isPublic": true, "isIndexable": true, "profileUrl": "https://site.social/@public"})

	// A Stream written by the public User
	stream := insertVersion45Record(t, database, "Stream", bson.M{"url": "https://site.social/post", "attributedTo": bson.M{"userId": publicUser}})

	// SearchResults: a profile, a post, one whose object is gone, a remote one, and one already matched
	profileResult := insertVersion45Record(t, database, "SearchResult", bson.M{"local": true, "url": "https://site.social/@public"})
	streamResult := insertVersion45Record(t, database, "SearchResult", bson.M{"local": true, "url": "https://site.social/post", "objectId": primitive.NilObjectID})
	goneResult := insertVersion45Record(t, database, "SearchResult", bson.M{"local": true, "url": "https://site.social:8080/gone"})
	remoteResult := insertVersion45Record(t, database, "SearchResult", bson.M{"local": false, "url": "https://site.social/@public"})
	alreadyID := primitive.NewObjectID()
	alreadyResult := insertVersion45Record(t, database, "SearchResult", bson.M{"local": true, "url": "https://site.social/post", "objectId": alreadyID, "sourceDomain": "old.social"})

	for range 2 {

		require.NoError(t, Version45(ctx, database))

		require.Equal(t, false, loadVersion45Record(t, database, "User", hiddenUser)["isIndexable"], "a hidden User is never indexed")
		require.Equal(t, true, loadVersion45Record(t, database, "User", publicUser)["isIndexable"], "a public User keeps their choice")

		profile := loadVersion45Record(t, database, "SearchResult", profileResult)
		require.Equal(t, publicUser, profile["objectId"])
		require.Equal(t, publicUser, profile["ownerId"], "a User owns their own profile")
		require.Equal(t, "site.social", profile["sourceDomain"])

		post := loadVersion45Record(t, database, "SearchResult", streamResult)
		require.Equal(t, stream, post["objectId"])
		require.Equal(t, publicUser, post["ownerId"], "a Stream is owned by its author")

		gone := loadVersion45Record(t, database, "SearchResult", goneResult)
		require.NotContains(t, gone, "objectId", "an object that no longer exists is left for the rebuild to remove")
		require.Equal(t, "site.social", gone["sourceDomain"], "the port is not part of the hostname")

		remote := loadVersion45Record(t, database, "SearchResult", remoteResult)
		require.NotContains(t, remote, "objectId", "a remote record names no local object")
		require.NotContains(t, remote, "sourceDomain")

		already := loadVersion45Record(t, database, "SearchResult", alreadyResult)
		require.Equal(t, alreadyID, already["objectId"], "a recorded object is kept")
		require.Equal(t, "old.social", already["sourceDomain"], "a recorded hostname is kept")
	}
}
