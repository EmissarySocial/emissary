package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestPostApplication confirms a registration is saved as a Mastodon app and answered with its secret
func TestPostApplication(t *testing.T) {

	site := m0NewSite(t)
	handler := PostApplication(site.server)

	t.Run("a host this server does not serve", func(t *testing.T) {
		application, err := handler(model.Authorization{}, txn.PostApplication{Host: m0UnknownHost, ClientName: "App"})
		m0RequireMisdirected(t, err)
		require.Equal(t, object.Application{}, application)
	})

	t.Run("an anonymous caller registers an app", func(t *testing.T) {

		application, err := handler(model.Authorization{}, txn.PostApplication{
			Host:         site.host,
			ClientName:   "Pinned App",
			RedirectURIs: "pinned://callback",
			Scopes:       "read write:statuses  push",
			Website:      "https://app.test",
		})

		require.NoError(t, err)
		require.Equal(t, "Pinned App", application.Name)
		require.Equal(t, "https://app.test", application.Website)
		require.Equal(t, []string{"pinned://callback"}, application.RedirectURIs)
		require.Equal(t, "pinned://callback", application.RedirectURI)
		require.Len(t, application.ClientSecret, 64)
		require.Equal(t, application.ID, application.ClientID, "a registered app is named by its record ID")

		// The scopes are split on single spaces, so a doubled space stores an empty scope
		require.Equal(t, []string{"read", "write:statuses", "", "push"}, []string(application.Scopes))

		// Confirm the stored record is marked as a Mastodon app
		clientID, err := primitive.ObjectIDFromHex(application.ID)
		require.NoError(t, err)

		stored := model.NewOAuthClient()
		require.NoError(t, site.factory.OAuthClient().LoadByClientID(site.session(t), clientID, &stored))
		require.True(t, stored.MastodonAPIClient)
		require.Equal(t, application.ClientSecret, stored.ClientSecret)
	})

	t.Run("a registration with no name is refused", func(t *testing.T) {
		application, err := handler(model.Authorization{}, txn.PostApplication{Host: site.host})
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
		require.Equal(t, object.Application{}, application)
	})

	t.Run("a website that is not a web address is refused", func(t *testing.T) {
		_, err := handler(model.Authorization{}, txn.PostApplication{Host: site.host, ClientName: "App", Website: "javascript:alert(1)"})
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
	})

	t.Run("several redirect addresses on separate lines are refused", func(t *testing.T) {

		// This looks wrong: Mastodon takes one address per line, but the string is stored as a single address
		_, err := handler(model.Authorization{}, txn.PostApplication{
			Host:         site.host,
			ClientName:   "Two",
			RedirectURIs: "one://a\ntwo://b",
			Scopes:       "read",
		})
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
	})

	t.Run("no scopes at all stores one empty scope", func(t *testing.T) {
		application, err := handler(model.Authorization{}, txn.PostApplication{Host: site.host, ClientName: "No Scopes"})
		require.NoError(t, err)
		require.Equal(t, []string{""}, []string(application.Scopes))
		require.Equal(t, []string{""}, application.RedirectURIs, "an absent address is stored as one empty address")
		require.Equal(t, "", application.RedirectURI)
	})
}

// TestGetApplication_VerifyCredentials confirms a token's own app is returned, and nothing else
func TestGetApplication_VerifyCredentials(t *testing.T) {

	site := m0NewSite(t)
	handler := GetApplication_VerifyCredentials(site.server)

	// Register an app to verify
	created, err := PostApplication(site.server)(model.Authorization{}, txn.PostApplication{
		Host:         site.host,
		ClientName:   "Verified App",
		RedirectURIs: "pinned://callback",
		Scopes:       "read",
	})
	require.NoError(t, err)

	clientID, err := primitive.ObjectIDFromHex(created.ID)
	require.NoError(t, err)

	t.Run("a host this server does not serve", func(t *testing.T) {
		_, err := handler(model.Authorization{ClientID: clientID}, txn.GetApplication_VerifyCredentials{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)
	})

	t.Run("the token's own app", func(t *testing.T) {
		application, err := handler(model.Authorization{ClientID: clientID}, txn.GetApplication_VerifyCredentials{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, created, application)
	})

	t.Run("a token with no app", func(t *testing.T) {
		application, err := handler(model.Authorization{UserID: primitive.NewObjectID()}, txn.GetApplication_VerifyCredentials{Host: site.host})
		require.True(t, derp.IsNotFound(err))
		require.Equal(t, object.Application{}, application)
	})

	t.Run("a token for an app that does not exist", func(t *testing.T) {
		_, err := handler(model.Authorization{ClientID: primitive.NewObjectID()}, txn.GetApplication_VerifyCredentials{Host: site.host})
		require.True(t, derp.IsNotFound(err))
	})
}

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
