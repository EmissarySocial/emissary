package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestOAuthClient_ValidateClientSecret accepts only the stored secret, and never an empty one, even for a
// client that has no secret of its own
func TestOAuthClient_ValidateClientSecret(t *testing.T) {

	database := newOAuthClientDatabase(t)
	session := newOAuthClientSession(t, database)
	service := newURLClientService()

	// A confidential client, with a secret
	confidential := model.NewOAuthClient()
	confidential.ClientSecret = "s3cret"
	_, err := database.Collection("OAuthClient").InsertOne(t.Context(), confidential)
	require.NoError(t, err)

	// A public client, which has no secret
	public := model.NewOAuthClient()
	public.ClientURL = "https://app.example/client.json"
	_, err = database.Collection("OAuthClient").InsertOne(t.Context(), public)
	require.NoError(t, err)

	require.NoError(t, service.ValidateClientSecret(session, confidential.ClientID, "s3cret"))
	require.True(t, derp.IsBadRequest(service.ValidateClientSecret(session, confidential.ClientID, "wrong")))
	require.True(t, derp.IsBadRequest(service.ValidateClientSecret(session, confidential.ClientID, "")))

	err = service.ValidateClientSecret(session, public.ClientID, "")
	require.True(t, derp.IsBadRequest(err), "an empty secret never matches a client that has none")
}
