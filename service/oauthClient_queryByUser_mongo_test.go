package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestOAuthClient_QueryByUserID returns each client a User has a live grant for, against a real MongoDB
func TestOAuthClient_QueryByUserID(t *testing.T) {

	database := newOAuthClientDatabase(t)
	session := newOAuthClientSession(t, database)

	tokenService := &OAuthUserToken{}
	service := &OAuthClient{oauthUserTokenService: tokenService}

	userID := primitive.NewObjectID()

	saveClient := func(name string) model.OAuthClient {
		client := model.NewOAuthClient()
		client.Name = name
		require.NoError(t, service.collection(session).Save(&client, "test"))
		return client
	}

	saveGrant := func(ownerID primitive.ObjectID, clientID primitive.ObjectID, deleted bool) {
		token := model.NewOAuthUserToken()
		token.UserID = ownerID
		token.ClientID = clientID
		if deleted {
			token.DeleteDate = 1
		}
		require.NoError(t, tokenService.collection(session).Save(&token, "test"))
	}

	iceCubes := saveClient("Ice Cubes")
	phanpy := saveClient("Phanpy")
	revoked := saveClient("Revoked App")
	strangers := saveClient("Someone Else's App")

	saveGrant(userID, iceCubes.ClientID, false)
	saveGrant(userID, iceCubes.ClientID, false) // Signed in twice, listed once
	saveGrant(userID, phanpy.ClientID, false)
	saveGrant(userID, revoked.ClientID, true) // Revoked grants are left out
	saveGrant(primitive.NewObjectID(), strangers.ClientID, false)

	clients, err := service.QueryByUserID(session, userID)
	require.NoError(t, err)

	names := []string{}
	for _, client := range clients {
		names = append(names, client.Name)
	}

	require.ElementsMatch(t, []string{"Ice Cubes", "Phanpy"}, names)

	// A User with no grants has no clients
	none, err := service.QueryByUserID(session, primitive.NewObjectID())
	require.NoError(t, err)
	require.Empty(t, none)
}
