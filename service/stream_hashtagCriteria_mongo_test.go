package service

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// TestHashtagNameCriteria matches a tag in any capitalization, and only that tag, against a real MongoDB
func TestHashtagNameCriteria(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)

	// One document per stored spelling
	for _, name := range []string{"Gardening", "GARDENING", "gardening", "gardeningtips", "a.b", "aXb"} {
		_, err := database.Collection("Stream").InsertOne(t.Context(), bson.M{"tags": bson.A{bson.M{"type": "Hashtag", "name": name}}})
		require.NoError(t, err)
	}

	count := func(names ...string) int64 {
		result, err := session.Collection("Stream").Count(HashtagNameCriteria(names))
		require.NoError(t, err)
		return result
	}

	require.Equal(t, int64(3), count("gardening"), "every capitalization of the tag")
	require.Equal(t, int64(3), count("Gardening", "gardening"), "duplicate spellings count each post once")
	require.Equal(t, int64(1), count("a.b"), "a dot is a dot, not a wildcard")
	require.Zero(t, count("garden"), "a prefix is not the tag")
	require.Zero(t, count(), "no names match nothing")
}
