package queries

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// TestSearchActivityStreamActors_URL confirms that an actor's home page is kept only when it is a
// plain string, so an actor whose url is a list of Links cannot fail the whole search
func TestSearchActivityStreamActors_URL(t *testing.T) {

	session := newFollowersTestSession(t)
	collection := session.Collection("Document")
	mongoCollection := mongoCollection(collection)
	ctx := context.Background()

	_, err := mongoCollection.Indexes().CreateOne(ctx, mongo.IndexModel{Keys: bson.D{{Key: "object.name", Value: "text"}}})
	require.NoError(t, err)

	actor := func(id string, url any) bson.M {
		object := bson.M{"id": id, "type": "Person", "name": "Phuzzy " + id}
		if url != nil {
			object["url"] = url
		}
		return bson.M{"actorId": primitive.NilObjectID, "metadata": bson.M{"documentCategory": "Actor"}, "object": object}
	}

	_, err = mongoCollection.InsertMany(ctx, []any{
		actor("https://feed.example/videos.xml", "https://video.example/channel"),
		actor("https://social.example/users/listed", bson.A{bson.M{"type": "Link", "href": "https://social.example/@listed", "mediaType": "text/html"}}),
		actor("https://social.example/users/none", nil),
	})
	require.NoError(t, err)

	results, err := SearchActivityStreamActors(collection, "Phuzzy")
	require.NoError(t, err)
	require.Len(t, results, 3)

	urls := map[string]string{}
	for _, result := range results {
		urls[result.ID] = result.URL
	}

	require.Equal(t, "https://video.example/channel", urls["https://feed.example/videos.xml"])
	require.Empty(t, urls["https://social.example/users/listed"])
	require.Empty(t, urls["https://social.example/users/none"])

}
