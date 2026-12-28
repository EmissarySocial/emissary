package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestFollowing_OmitsSecretFromErrors requires that no failure reports a Following's feed secret
func TestFollowing_OmitsSecretFromErrors(t *testing.T) {

	// BUG-191: these errors attached the whole Following, whose Secret authenticates its feed
	const secret = "following-feed-s3cret"
	service := Following{}

	// requireSite fails unless err came from the named site, carrying no secret
	requireSite := func(t *testing.T, err error, location string, message string) {
		t.Helper()
		require.Equal(t, location, derp.Location(err))
		require.Equal(t, message, derp.Message(err))
		secretcheck.RequireAbsent(t, err, secret)
	}

	t.Run("Save fails validation", func(t *testing.T) {
		following := newTestFollowing(secret)
		following.URL = ""
		err := service.Save(brokenSession{}, &following, "test")
		requireSite(t, err, "service.Following.Save", "Validating Following record")
	})

	t.Run("Delete fails to write", func(t *testing.T) {
		following := newTestFollowing(secret)
		err := service.Delete(brokenSession{}, &following, "test")
		requireSite(t, err, "service.Following.Delete", "Deleting Following")
	})

	t.Run("SetStatusLoading fails to write", func(t *testing.T) {
		following := newTestFollowing(secret)
		err := service.SetStatusLoading(brokenSession{}, &following)
		requireSite(t, err, "service.Following.SetStatusLoading", "Saving Following")
	})
}

// newTestFollowing returns a valid Following that carries the provided feed secret
func newTestFollowing(secret string) model.Following {
	following := model.NewFollowing()
	following.UserID = primitive.NewObjectID()
	following.FolderID.Set(primitive.NewObjectID())
	following.URL = "https://feed.example/rss"
	following.Secret = secret
	return following
}
