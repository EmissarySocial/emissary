package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestOAuthUserToken_LoadByUserAndScope finds a User's token by one of its scopes, against a real MongoDB
func TestOAuthUserToken_LoadByUserAndScope(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)
	service := &OAuthUserToken{}

	userID := primitive.NewObjectID()

	token := model.NewOAuthUserToken()
	token.UserID = userID
	token.ClientID = primitive.NewObjectID()
	token.Scopes = []string{"read", "write:statuses"}
	require.NoError(t, service.collection(session).Save(&token, "test"))

	t.Run("GrantedScope", func(t *testing.T) {
		result := model.NewOAuthUserToken()
		require.NoError(t, service.LoadByUserAndScope(session, userID, "write:statuses", &result))
		require.Equal(t, token.OAuthUserTokenID, result.OAuthUserTokenID)
	})

	t.Run("ScopeNotGranted", func(t *testing.T) {
		result := model.NewOAuthUserToken()
		err := service.LoadByUserAndScope(session, userID, "admin:write", &result)
		require.True(t, derp.IsNotFound(err), "a scope the token lacks is not found, not a query error: %v", err)
	})

	t.Run("AnotherUser", func(t *testing.T) {
		result := model.NewOAuthUserToken()
		err := service.LoadByUserAndScope(session, primitive.NewObjectID(), "read", &result)
		require.True(t, derp.IsNotFound(err))
	})
}
