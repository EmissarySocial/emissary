package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestCreateFromUser_Scopes grants a registered scope, and refuses one the client never registered
func TestCreateFromUser_Scopes(t *testing.T) {

	service, session := newTestOAuthUserTokenService(t)
	service.oauthClientService = &OAuthClient{}

	client := model.NewOAuthClient()
	client.Scopes = append(client.Scopes, "read")
	require.NoError(t, session.Collection("OAuthClient").Save(&client, "test"))

	user := model.NewUser()
	user.UserID = primitive.NewObjectID()

	// A registered scope is granted
	grant, err := service.CreateFromUser(session, &user, client.ClientID, "read")
	require.NoError(t, err)
	require.Equal(t, []string{"read"}, []string(grant.Scopes))

	// No scope falls back to the client's own
	grant, err = service.CreateFromUser(session, &user, client.ClientID, "")
	require.NoError(t, err)
	require.Equal(t, []string{"read"}, []string(grant.Scopes))

	// A scope the client never registered is refused
	_, err = service.CreateFromUser(session, &user, client.ClientID, "read admin:write")
	require.True(t, derp.IsBadRequest(err), "an unregistered scope is refused")
}
