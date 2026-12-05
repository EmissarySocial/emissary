package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestGetFollowRequests confirms the list is always an empty array with no paging, whoever asks
func TestGetFollowRequests(t *testing.T) {

	// The handler never reads its factory, so none is needed
	handler := GetFollowRequests(nil)

	check := func(name string, auth model.Authorization, transaction txn.GetFollowRequests) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			accounts, pageInfo, err := handler(auth, transaction)
			require.NoError(t, err)
			require.NotNil(t, accounts, "apps decode this as an array, never null")
			require.Empty(t, accounts)
			require.Equal(t, toot.PageInfo{}, pageInfo)
		})
	}

	check("an anonymous caller", model.Authorization{}, txn.GetFollowRequests{})
	check("a signed-in User", model.Authorization{UserID: primitive.NewObjectID()}, txn.GetFollowRequests{Host: "example.com"})
	check("a host this server does not serve", model.Authorization{}, txn.GetFollowRequests{Host: "unknown.test"})
}

// TestPostFollowRequest confirms accepting or rejecting any follow request is a 404
func TestPostFollowRequest(t *testing.T) {

	auth := model.Authorization{UserID: primitive.NewObjectID()}

	t.Run("authorize", func(t *testing.T) {
		relationship, err := PostFollowRequest_Authorize(nil)(auth, txn.PostFollowRequest_Authorize{})
		require.Equal(t, object.Relationship{}, relationship)
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
		require.Equal(t, "Follow request not found", derp.Message(err))
	})

	t.Run("reject", func(t *testing.T) {
		relationship, err := PostFollowRequest_Reject(nil)(auth, txn.PostFollowRequest_Reject{})
		require.Equal(t, object.Relationship{}, relationship)
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
		require.Equal(t, "Follow request not found", derp.Message(err))
	})

	t.Run("an anonymous caller gets the same answer", func(t *testing.T) {
		_, err := PostFollowRequest_Reject(nil)(model.Authorization{}, txn.PostFollowRequest_Reject{})
		require.True(t, derp.IsNotFound(err))
	})
}
