package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestHashtagOnlySpellings drops spellings that only an @mention could hold
func TestHashtagOnlySpellings(t *testing.T) {

	spellings := []string{"gardening", "bob@server.social", "Gardening"}

	require.Equal(t, []string{"gardening", "Gardening"}, hashtagOnlySpellings(spellings))
	require.Equal(t, []string{"gardening", "bob@server.social", "Gardening"}, spellings, "the caller's slice is unchanged")
	require.Empty(t, hashtagOnlySpellings([]string{"bob@server.social"}))
}

// TestHasHashtag keeps a post with a #hashtag in any of the queried spellings, and never for an @mention
func TestHasHashtag(t *testing.T) {

	tags := model.TagList{
		model.NewTag(vocab.LinkTypeHashtag, "Gardening"),
		model.NewTag(vocab.LinkTypeMention, "gardening@server.social"),
	}

	// Found under a canonical spelling other than the one requested
	require.True(t, hasHashtag(tags, []string{"garden_ing", "Gardening"}))

	// Any capitalization
	require.True(t, hasHashtag(tags, []string{"GARDENING"}))

	// A mention with the same name is not a hashtag
	require.False(t, hasHashtag(tags, []string{"gardening@server.social"}))

	// No matching hashtag at all
	require.False(t, hasHashtag(tags, []string{"cooking"}))
}
