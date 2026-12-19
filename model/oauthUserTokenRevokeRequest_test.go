package model

import (
	"testing"

	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestOAuthUserTokenRevokeRequest_Validate names the field it refuses, spelled as the request spells it
func TestOAuthUserTokenRevokeRequest_Validate(t *testing.T) {

	client := NewOAuthClient()
	client.ClientID = primitive.NewObjectID()
	client.ClientSecret = "s3cr3t"

	wrongID := OAuthUserTokenRevokeRequest{ClientID: "someone-else", ClientSecret: "s3cr3t"}
	require.Equal(t, "Invalid client_id", derp.Message(wrongID.Validate(client)))

	wrongSecret := OAuthUserTokenRevokeRequest{ClientID: client.ClientID.Hex(), ClientSecret: "guess"}
	require.Equal(t, "Invalid client_secret", derp.Message(wrongSecret.Validate(client)))

	valid := OAuthUserTokenRevokeRequest{ClientID: client.ClientID.Hex(), ClientSecret: "s3cr3t"}
	require.NoError(t, valid.Validate(client))
}
