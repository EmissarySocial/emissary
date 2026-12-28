package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStream_QuerySharesByUser pins that a User's published shares of one page are found, oldest first
func TestStream_QuerySharesByUser(t *testing.T) {

	test := newMastodonListTest(t)

	const article = "https://blog.example/articles/1"

	share := func(publishDate int64) func(*model.Stream) {
		return func(stream *model.Stream) {
			stream.TemplateID = "outbox-share"
			stream.SharedURL = article
			stream.PublishDate = publishDate
		}
	}

	test.add(t, "second", share(200))
	test.add(t, "first", share(100))

	test.add(t, "draft", func(stream *model.Stream) {
		share(300)(stream)
		stream.IsOutbox.Set(false)
	})

	test.add(t, "elsewhere", func(stream *model.Stream) {
		share(300)(stream)
		stream.SharedURL = "https://blog.example/articles/2"
	})

	test.add(t, "stranger", func(stream *model.Stream) {
		share(300)(stream)
		stream.AttributedTo.UserID = primitive.NewObjectID()
	})

	t.Run("the User's published shares of the page, oldest first", func(t *testing.T) {
		result, err := test.service.QuerySharesByUser(test.session, test.ownerID, article)
		require.NoError(t, err)
		require.Equal(t, []string{"first", "second"}, streamLabels(result))
	})

	t.Run("an empty address or a zero ID finds nothing, and asks nothing", func(t *testing.T) {
		result, err := test.service.QuerySharesByUser(nil, test.ownerID, "")
		require.NoError(t, err)
		require.Empty(t, result)

		result, err = test.service.QuerySharesByUser(nil, primitive.NilObjectID, article)
		require.NoError(t, err)
		require.Empty(t, result)
	})
}
