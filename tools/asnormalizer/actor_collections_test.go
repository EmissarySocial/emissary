package asnormalizer

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestActor_CollectionsAsObjects keeps a collection's address whether it is given as a string or as an embedded object
func TestActor_CollectionsAsObjects(t *testing.T) {

	collection := func(id string) map[string]any {
		return map[string]any{"id": id, "type": "OrderedCollection", "totalItems": 3}
	}

	embedded := Actor(streams.NewDocument(map[string]any{
		"id":        "https://remote.example/users/ann",
		"type":      "Person",
		"inbox":     collection("https://remote.example/users/ann/inbox"),
		"followers": collection("https://remote.example/users/ann/followers"),
		"following": collection("https://remote.example/users/ann/following"),
		"liked":     collection("https://remote.example/users/ann/liked"),
		"featured":  collection("https://remote.example/users/ann/featured"),
	}))

	require.Equal(t, "https://remote.example/users/ann/inbox", embedded[vocab.PropertyInbox])
	require.Equal(t, "https://remote.example/users/ann/followers", embedded[vocab.PropertyFollowers])
	require.Equal(t, "https://remote.example/users/ann/following", embedded[vocab.PropertyFollowing])
	require.Equal(t, "https://remote.example/users/ann/liked", embedded[vocab.PropertyLiked])
	require.Equal(t, "https://remote.example/users/ann/featured", embedded[vocab.PropertyFeatured])

	// A bare address still reads as before
	bare := Actor(streams.NewDocument(map[string]any{
		"id":    "https://remote.example/users/bo",
		"type":  "Person",
		"inbox": "https://remote.example/users/bo/inbox",
	}))

	require.Equal(t, "https://remote.example/users/bo/inbox", bare[vocab.PropertyInbox])
}
