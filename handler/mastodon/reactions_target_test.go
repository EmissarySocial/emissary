package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestReactionFallbackURL turns only a real post into an address, and never echoes a raw ID back as one
func TestReactionFallbackURL(t *testing.T) {

	mine := primitive.NewObjectID()

	// loadNewsItemURL knows only the caller's own inbox item
	loadNewsItemURL := func(newsItemID primitive.ObjectID) (string, error) {
		if newsItemID == mine {
			return "https://remote.example/notes/1", nil
		}
		return "", derp.NotFound("test", "NewsItem not found")
	}

	// An encoded remote post
	postURL, err := reactionFallbackURL(model.EncodeRemoteStatusID("https://remote.example/notes/2"), loadNewsItemURL)
	require.NoError(t, err)
	require.Equal(t, "https://remote.example/notes/2", postURL)

	// The caller's own inbox item
	postURL, err = reactionFallbackURL(mine.Hex(), loadNewsItemURL)
	require.NoError(t, err)
	require.Equal(t, "https://remote.example/notes/1", postURL)

	// Someone else's inbox item, a raw URL, and nonsense are all not found
	for _, statusID := range []string{primitive.NewObjectID().Hex(), "https://anything.example/x", "not-an-id", ""} {
		postURL, err = reactionFallbackURL(statusID, loadNewsItemURL)
		require.True(t, derp.IsNotFound(err), statusID)
		require.Empty(t, postURL, statusID)
	}
}

// TestReactionFallbackURL_BoostWrapper resolves a boost wrapper's ID to the boosted post's address
func TestReactionFallbackURL_BoostWrapper(t *testing.T) {

	newsItemID := primitive.NewObjectID()
	postURL := "https://remote.example/posts/1"

	loadNewsItemURL := func(id primitive.ObjectID) (string, error) {
		require.Equal(t, newsItemID, id)
		return postURL, nil
	}

	result, err := reactionFallbackURL(boostWrapperID(newsItemID.Hex()), loadNewsItemURL)
	require.NoError(t, err)
	require.Equal(t, postURL, result)
}
