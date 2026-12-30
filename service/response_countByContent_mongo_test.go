package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestResponse_CountByContent tallies only live Responses of the requested type, against a real MongoDB
func TestResponse_CountByContent(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)
	service := &Response{}

	const object = "https://remote.example/notes/1"

	save := func(responseType string, content string, deleted bool) {
		response := model.NewResponse()
		response.UserID = primitive.NewObjectID()
		response.Object = object
		response.Type = responseType
		response.Content = content
		if deleted {
			response.DeleteDate = 1
		}
		require.NoError(t, service.collection(session).Save(&response, "test"))
	}

	save(vocab.ActivityTypeLike, "👍", false)
	save(vocab.ActivityTypeLike, "👍", false)
	save(vocab.ActivityTypeLike, "🎉", false)
	save(vocab.ActivityTypeLike, "👍", true)     // Deleted: not counted
	save(vocab.ActivityTypeAnnounce, "", false) // Another type: not counted
	save(vocab.ActivityTypeDislike, "👎", false)

	likes, err := service.CountByContent(session, object, vocab.ActivityTypeLike)
	require.NoError(t, err)
	require.Equal(t, 2, likes["👍"])
	require.Equal(t, 1, likes["🎉"])
	require.Len(t, likes, 2, "no deleted rows, and no other types")

	dislikes, err := service.CountByContent(session, object, vocab.ActivityTypeDislike)
	require.NoError(t, err)
	require.Equal(t, 1, dislikes["👎"])
	require.Len(t, dislikes, 1)
}
