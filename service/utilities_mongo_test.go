package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// TestWithoutTransaction_RemovesTheSession verifies that the transaction's session is removed, so
// another client accepts the context, and that the deadline, cancellation, and values are kept
func TestWithoutTransaction_RemovesTheSession(t *testing.T) {

	// Two databases with their own clients, as the shared database and a Domain's database have
	domain := newDomainTestDatabase(t)
	common := newDomainTestDatabase(t)

	mongoSession, err := domain.Client().StartSession()
	require.NoError(t, err)
	t.Cleanup(func() { mongoSession.EndSession(context.Background()) })

	// A context that carries a value, a deadline, and the Domain client's session
	deadline := time.Now().Add(time.Hour)
	parent, cancel := context.WithDeadline(context.WithValue(context.Background(), withoutTransactionKey{}, "kept"), deadline)
	t.Cleanup(cancel)

	ctx := mongo.NewSessionContext(parent, mongoSession)
	require.NotNil(t, mongo.SessionFromContext(ctx), "the fixture carries a session")

	// The other client refuses the session...
	_, err = common.Collection("Document").CountDocuments(ctx, bson.M{})
	require.ErrorIs(t, err, mongo.ErrWrongClient)

	// ...and accepts the context once the session is removed
	result := withoutTransaction(ctx)
	require.Nil(t, mongo.SessionFromContext(result))

	_, err = common.Collection("Document").CountDocuments(result, bson.M{})
	require.NoError(t, err)

	// The value and the deadline are kept, and the caller's context still carries its session
	require.Equal(t, "kept", result.Value(withoutTransactionKey{}))

	resultDeadline, hasDeadline := result.Deadline()
	require.True(t, hasDeadline)
	require.Equal(t, deadline, resultDeadline)

	require.NotNil(t, mongo.SessionFromContext(ctx))

	// Canceling the caller's context cancels this one too
	cancel()
	require.ErrorIs(t, result.Err(), context.Canceled)
}
