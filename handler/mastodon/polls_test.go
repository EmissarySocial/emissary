package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestPolls_AreNotFound confirms reading or voting on a poll is a 404 with no result, for every caller
func TestPolls_AreNotFound(t *testing.T) {

	user := model.Authorization{UserID: primitive.NewObjectID()}

	t.Run("reading a poll is not found", func(t *testing.T) {
		polls, err := GetPoll(nil)(user, txn.GetPoll{ID: "34830"})
		require.Nil(t, polls)
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
		require.Equal(t, "Poll not found", derp.Message(err))
	})

	t.Run("reading a poll anonymously with no ID is not found", func(t *testing.T) {
		polls, err := GetPoll(nil)(model.Authorization{}, txn.GetPoll{})
		require.Nil(t, polls)
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
	})

	t.Run("voting on a poll is not found", func(t *testing.T) {
		polls, err := PostPoll_Votes(nil)(user, txn.PostPoll_Votes{ID: "34830"})
		require.Nil(t, polls)
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
		require.Equal(t, "Poll not found", derp.Message(err))
	})

	t.Run("voting anonymously with no ID is not found", func(t *testing.T) {
		polls, err := PostPoll_Votes(nil)(model.Authorization{}, txn.PostPoll_Votes{})
		require.Nil(t, polls)
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
	})
}
