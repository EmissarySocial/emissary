package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestTagFollowing_Live covers following, listing, and unfollowing a hashtag, and the names that are refused
func TestTagFollowing_Live(t *testing.T) {

	live := m2NewLive(t)
	session := live.m2Session(t)
	user := model.Authorization{UserID: primitive.NewObjectID()}

	// followed returns the names of the hashtags that the User follows
	followed := func(t *testing.T) []string {
		t.Helper()
		tags, _, err := GetFollowedTags(live.server)(user, txn.GetFollowedTags{Host: live.host})
		require.NoError(t, err)

		result := make([]string, 0, len(tags))
		for _, tag := range tags {
			require.True(t, tag.Following)
			result = append(result, tag.Name)
		}
		return result
	}

	t.Run("a followed hashtag is listed once, however often it is followed", func(t *testing.T) {
		for _, name := range []string{"cats", "#cats", "CATS"} {
			tag, err := PostTag_Follow(live.server)(user, txn.PostTag_Follow{Host: live.host, ID: name})
			require.NoError(t, err)
			require.True(t, tag.Following)
		}
		require.Equal(t, []string{"cats"}, followed(t))
	})

	t.Run("an unfollowed hashtag is no longer listed", func(t *testing.T) {
		tag, err := PostTag_Unfollow(live.server)(user, txn.PostTag_Unfollow{Host: live.host, ID: "cats"})
		require.NoError(t, err)
		require.Equal(t, "cats", tag.Name)
		require.False(t, tag.Following)
		require.Empty(t, followed(t))
	})

	t.Run("a hashtag the admin has blocked is refused", func(t *testing.T) {
		searchTag := model.NewSearchTag()
		searchTag.Name = "dogs"
		searchTag.StateID = model.SearchTagStateBlocked
		require.NoError(t, live.factory.SearchTag().Save(session, &searchTag, "test"))

		tag, err := PostTag_Follow(live.server)(user, txn.PostTag_Follow{Host: live.host, ID: "dogs"})
		require.Equal(t, object.Tag{}, tag)
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
		require.Empty(t, followed(t))
	})

	t.Run("a hashtag with no name is refused", func(t *testing.T) {
		tag, err := PostTag_Follow(live.server)(user, txn.PostTag_Follow{Host: live.host, ID: "#"})
		require.Equal(t, object.Tag{}, tag)
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
	})
}

// TestTagFollows_RequireSignIn refuses tag follows from callers who aren't signed in, before touching the database
func TestTagFollows_RequireSignIn(t *testing.T) {

	_, err := PostTag_Follow(nil)(model.Authorization{}, txn.PostTag_Follow{ID: "cats"})
	require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))

	_, err = PostTag_Unfollow(nil)(model.Authorization{}, txn.PostTag_Unfollow{ID: "cats"})
	require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))

	_, _, err = GetFollowedTags(nil)(model.Authorization{}, txn.GetFollowedTags{})
	require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
}

// TestFollowedTag describes a tag on this server, with its link and follow state
func TestFollowedTag(t *testing.T) {

	tag := followedTag("example.com", "cat lovers", true)

	require.Equal(t, "cat lovers", tag.Name)
	require.Equal(t, "https://example.com/tags/cat%20lovers", tag.URL)
	require.True(t, tag.Following)
	require.NotNil(t, tag.History)
}

// TestFollowedTagsLimit keeps the page size within Mastodon's bounds
func TestFollowedTagsLimit(t *testing.T) {
	require.Equal(t, int64(followedTagsDefault), followedTagsLimit(0))
	require.Equal(t, int64(followedTagsDefault), followedTagsLimit(-5))
	require.Equal(t, int64(20), followedTagsLimit(20))
	require.Equal(t, int64(followedTagsMax), followedTagsLimit(1000))
}
