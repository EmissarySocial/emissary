package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStream_QueryPublicOutbox_RefusesAnEmptyUser confirms that the zero UserID is refused before
// any query, because it would match every Stream with no author
func TestStream_QueryPublicOutbox_RefusesAnEmptyUser(t *testing.T) {

	service := &Stream{}

	result, err := service.QueryPublicOutbox(nil, primitive.NilObjectID)

	require.Error(t, err)
	require.Equal(t, 400, derp.ErrorCode(err))
	require.Nil(t, result)
}

// TestPublicOutboxCriteria confirms the three terms of the public outbox, which are
// the terms idx_Stream_OutboxByAuthor needs and the public-only rule
func TestPublicOutboxCriteria(t *testing.T) {

	userID := primitive.NewObjectID()
	found := map[string]any{}

	publicOutboxCriteria(userID).Match(func(predicate exp.Predicate) bool {
		require.Equal(t, exp.OperatorEqual, predicate.Operator, "field %q", predicate.Field)
		found[predicate.Field] = predicate.Value
		return true
	})

	require.Equal(t, map[string]any{
		"attributedTo.userId": userID,
		"isOutbox":            true,
		"defaultAllow":        model.MagicGroupIDAnonymous,
	}, found)
}
