package queries

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// TestRawUpdate_ErrorNamesOnlyTheCollection confirms that a failed update reports its collection,
// and carries neither the criteria nor the update, which can hold a secret
func TestRawUpdate_ErrorNamesOnlyTheCollection(t *testing.T) {

	session := newFollowersTestSession(t)

	criteria := exp.Equal("vault.encrypted.apiKey", "criteria-ciphertext")
	update := bson.M{"$notAnOperator": bson.M{"token": "update-secret"}}

	err := RawUpdate(context.Background(), session.Collection("UserConnection"), criteria, update)

	require.Error(t, err)

	// The collection is named, in at least one form that a reporter stores
	forms, findErr := secretcheck.Find(err, "UserConnection")
	require.NoError(t, findErr)
	require.NotEmpty(t, forms)

	secretcheck.RequireAbsent(t, err, "criteria-ciphertext")
	secretcheck.RequireAbsent(t, err, "update-secret")
}
