package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestActivityStream_QueryByContext_NoDatabase reports a database it cannot reach, instead of an empty thread
func TestActivityStream_QueryByContext_NoDatabase(t *testing.T) {

	service := &ActivityStream{}

	documents, err := service.QueryByContext(context.Background(), primitive.NilObjectID, "https://example.com/context/1", 0, 10)
	require.Error(t, err, "a lost database must not read as 'this thread is empty'")
	require.Empty(t, documents)
}

// TestActivityStream_QueryByContext_EmptyContext still answers an empty context with nothing, and no error
func TestActivityStream_QueryByContext_EmptyContext(t *testing.T) {

	documents, err := (&ActivityStream{}).QueryByContext(context.Background(), primitive.NilObjectID, "", 0, 10)
	require.NoError(t, err)
	require.Empty(t, documents)
}
