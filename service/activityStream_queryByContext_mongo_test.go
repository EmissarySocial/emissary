package service

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestActivityStream_QueryByContext_FindsThread returns a thread's cached posts, oldest first, and no others
func TestActivityStream_QueryByContext_FindsThread(t *testing.T) {

	service := newLikesTestService(t)

	const thread = "https://remote.test/contexts/1"

	saveNote := func(id string, context string, published string) {
		require.NoError(t, service.Save(streams.NewDocument(map[string]any{
			vocab.PropertyID:        id,
			vocab.PropertyType:      vocab.ObjectTypeNote,
			vocab.PropertyContext:   context,
			vocab.PropertyPublished: published,
		})))
	}

	saveNote("https://remote.test/notes/2", thread, "2026-01-02T00:00:00Z")
	saveNote("https://remote.test/notes/1", thread, "2026-01-01T00:00:00Z")
	saveNote("https://remote.test/notes/other", "https://remote.test/contexts/2", "2026-01-03T00:00:00Z")

	documents, err := service.QueryByContext(t.Context(), primitive.NilObjectID, thread, 0, 10)
	require.NoError(t, err)

	ids := make([]string, 0, len(documents))
	for _, document := range documents {
		ids = append(ids, document.ID())
	}

	require.Equal(t, []string{"https://remote.test/notes/1", "https://remote.test/notes/2"}, ids)
}
