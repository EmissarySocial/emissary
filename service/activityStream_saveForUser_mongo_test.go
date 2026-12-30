package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestActivityStream_SaveForUser confirms that a document with no addressing is kept for one User,
// and that a save that names no User is refused instead of being stored for everyone
func TestActivityStream_SaveForUser(t *testing.T) {

	const url = "https://remote.example/notes/unaddressed"

	service := newLikesTestService(t)
	alice := primitive.NewObjectID()
	note := map[string]any{vocab.PropertyID: url, vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyContent: "Hello"}

	require.True(t, derp.IsBadRequest(service.SaveForUser(primitive.NilObjectID, streams.NewDocument(note))))

	copies, err := service.CachedCopies(t.Context(), url)
	require.NoError(t, err)
	require.Empty(t, copies)

	require.NoError(t, service.SaveForUser(alice, streams.NewDocument(note)))

	loaded, err := service.UserClient(alice).Load(url, ascache.WithCacheOnly())
	require.NoError(t, err)
	require.Equal(t, "Hello", loaded.Content())

	_, err = service.UserClient(primitive.NewObjectID()).Load(url, ascache.WithCacheOnly())
	require.True(t, derp.IsNotFound(err))

	_, err = service.AppClient().Load(url, ascache.WithCacheOnly())
	require.True(t, derp.IsNotFound(err))
}
