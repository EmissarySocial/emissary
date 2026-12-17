package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestOAuthUserToken_IsMyself matches only the grant's own User, and never an anonymous caller,
// even on a grant that names no User
func TestOAuthUserToken_IsMyself(t *testing.T) {

	owner := primitive.NewObjectID()

	grant := NewOAuthUserToken()
	grant.UserID = owner
	require.True(t, grant.IsMyself(owner))
	require.False(t, grant.IsMyself(primitive.NewObjectID()))
	require.False(t, grant.IsMyself(primitive.NilObjectID))

	empty := NewOAuthUserToken()
	require.False(t, empty.IsMyself(primitive.NilObjectID), "an anonymous caller never owns a grant that names no User")
}
