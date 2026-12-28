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

// TestTagFollowing_IsRefused confirms following and unfollowing a hashtag are a 422 with an empty Tag
func TestTagFollowing_IsRefused(t *testing.T) {

	user := model.Authorization{UserID: primitive.NewObjectID()}

	check := func(name string, call func() (object.Tag, error)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			tag, err := call()
			require.Equal(t, object.Tag{}, tag, "no hashtag is shown as followed")
			require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
			require.Equal(t, "Followed hashtags are not supported on this server yet", derp.Message(err))
		})
	}

	check("following a hashtag is refused", func() (object.Tag, error) {
		return PostTag_Follow(nil)(user, txn.PostTag_Follow{ID: "cats"})
	})

	check("following with no hashtag, anonymously, is refused", func() (object.Tag, error) {
		return PostTag_Follow(nil)(model.Authorization{}, txn.PostTag_Follow{})
	})

	check("unfollowing a hashtag is refused", func() (object.Tag, error) {
		return PostTag_Unfollow(nil)(user, txn.PostTag_Unfollow{ID: "cats"})
	})

	check("unfollowing with no hashtag, anonymously, is refused", func() (object.Tag, error) {
		return PostTag_Unfollow(nil)(model.Authorization{}, txn.PostTag_Unfollow{})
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
