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
