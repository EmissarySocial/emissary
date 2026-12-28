package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestFollowingInList moves an account out of the named list only, and anywhere when no list is named
func TestFollowingInList(t *testing.T) {

	gardening := primitive.NewObjectID()
	photography := primitive.NewObjectID()

	following := model.NewFollowing()
	following.FolderID.Set(gardening)

	require.True(t, followingInList(following, gardening), "in the named list")
	require.False(t, followingInList(following, photography), "in a different list, so it stays put")
	require.True(t, followingInList(following, primitive.NilObjectID), "no list named, as when adding to a list")
}
