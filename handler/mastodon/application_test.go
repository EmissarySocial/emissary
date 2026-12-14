package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestTokenClientID confirms an app token names its own client with no query, and a User's token
// names the client recorded on its grant
func TestTokenClientID(t *testing.T) {

	clientID := primitive.NewObjectID()

	unused := func(primitive.ObjectID, primitive.ObjectID) (model.OAuthUserToken, error) {
		t.Fatal("an app token carries its client, so no grant is loaded")
		return model.OAuthUserToken{}, nil
	}

	got, err := tokenClientID(model.Authorization{APIUser: true, ClientID: clientID}, unused)
	require.NoError(t, err)
	require.Equal(t, clientID, got)

	// A User's token carries no client, only its grant
	userID := primitive.NewObjectID()
	grantID := primitive.NewObjectID()
	userToken := model.Authorization{APIUser: true, UserID: userID, OAuthUserTokenID: grantID}

	var askedUser, askedGrant primitive.ObjectID

	found := func(user primitive.ObjectID, grant primitive.ObjectID) (model.OAuthUserToken, error) {
		askedUser, askedGrant = user, grant
		result := model.NewOAuthUserToken()
		result.ClientID = clientID
		return result, nil
	}

	got, err = tokenClientID(userToken, found)
	require.NoError(t, err)
	require.Equal(t, clientID, got)
	require.Equal(t, userID, askedUser, "the grant is loaded for the token's own User")
	require.Equal(t, grantID, askedGrant)

	// A grant that cannot be loaded names no client
	revoked := func(primitive.ObjectID, primitive.ObjectID) (model.OAuthUserToken, error) {
		return model.OAuthUserToken{}, derp.NotFound("test", "OAuthUserToken not found")
	}

	got, err = tokenClientID(userToken, revoked)
	require.True(t, derp.IsNotFound(err))
	require.True(t, got.IsZero())
}

// TestVerifiedApplication confirms "verify app credentials" describes the client and never returns its secret
func TestVerifiedApplication(t *testing.T) {

	client := model.NewOAuthClient()
	client.Name = "Ivory"
	client.Website = "https://tapbots.com/ivory"
	client.ClientSecret = "stored-client-s3cr3t"
	client.Scopes = []string{"read", "write"}
	client.RedirectURIs = []string{"com.tapbots.Ivory.19300:/request_token"}
	client.MastodonAPIClient = true

	application := verifiedApplication(client)

	require.Equal(t, client.ClientID.Hex(), application.ID)
	require.Equal(t, client.ClientID.Hex(), application.ClientID)
	require.Equal(t, "Ivory", application.Name)
	require.Equal(t, "https://tapbots.com/ivory", application.Website)
	require.Equal(t, []string{"read", "write"}, application.Scopes)
	require.Equal(t, []string{"com.tapbots.Ivory.19300:/request_token"}, application.RedirectURIs)
	require.Empty(t, application.ClientSecret, "a token never reads the secret back")
	require.Equal(t, "stored-client-s3cr3t", client.ClientSecret, "the caller's client is not changed")
}
