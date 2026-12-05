package model

import (
	"testing"

	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestNewOAuthUserTokenRevokeRequest confirms a new request is entirely empty.
func TestNewOAuthUserTokenRevokeRequest(t *testing.T) {
	require.Equal(t, OAuthUserTokenRevokeRequest{}, NewOAuthUserTokenRevokeRequest())
}

// TestOAuthUserTokenRevokeRequest_Validate confirms the request must name the client's hex ID and its secret.
func TestOAuthUserTokenRevokeRequest_Validate(t *testing.T) {

	newClient := func() OAuthClient {
		client := NewOAuthClient()
		client.ClientSecret = "stored-s3cr3t"
		return client
	}

	// checkRejected defines one request that fails with the given message and reveals no secret
	checkRejected := func(name string, change func(*OAuthClient, *OAuthUserTokenRevokeRequest), message string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			client := newClient()
			request := OAuthUserTokenRevokeRequest{ClientID: client.ClientID.Hex(), ClientSecret: "stored-s3cr3t", Token: "token"}
			change(&client, &request)

			err := request.Validate(client)
			require.Error(t, err)
			require.Equal(t, message, derp.Message(err))
			require.Equal(t, 400, derp.ErrorCode(err))
			secretcheck.RequireAbsent(t, err, "stored-s3cr3t")
			secretcheck.RequireAbsent(t, err, "presented-s3cr3t")
		})
	}

	t.Run("a matching ID and secret pass", func(t *testing.T) {
		client := newClient()
		request := OAuthUserTokenRevokeRequest{ClientID: client.ClientID.Hex(), ClientSecret: "stored-s3cr3t"}
		require.NoError(t, request.Validate(client))
	})

	t.Run("a public client passes with an empty secret", func(t *testing.T) {
		client := NewOAuthClient()
		request := OAuthUserTokenRevokeRequest{ClientID: client.ClientID.Hex()}
		require.NoError(t, request.Validate(client))
	})

	t.Run("the token itself is never inspected", func(t *testing.T) {
		client := newClient()
		request := OAuthUserTokenRevokeRequest{ClientID: client.ClientID.Hex(), ClientSecret: "stored-s3cr3t", Token: ""}
		require.NoError(t, request.Validate(client))
	})

	// The message's odd capital "D" is what the code returns today
	checkRejected("an empty client_id", func(_ *OAuthClient, request *OAuthUserTokenRevokeRequest) {
		request.ClientID = ""
	}, "Invalid client_iD")

	checkRejected("another client's ID", func(_ *OAuthClient, request *OAuthUserTokenRevokeRequest) {
		request.ClientID = "0123456789abcdef01234567"
	}, "Invalid client_iD")

	checkRejected("the hex ID in upper case", func(client *OAuthClient, request *OAuthUserTokenRevokeRequest) {
		client.ClientID = objectID("abcdefabcdefabcdefabcdef")
		request.ClientID = "ABCDEFABCDEFABCDEFABCDEF"
	}, "Invalid client_iD")

	// Unlike OAuthUserTokenRequest.Validate, the client's URL is not accepted as its ID here
	checkRejected("the client URL in place of the hex ID", func(client *OAuthClient, request *OAuthUserTokenRevokeRequest) {
		client.ClientURL = "https://app.example.com/client.json"
		request.ClientID = "https://app.example.com/client.json"
	}, "Invalid client_iD")

	checkRejected("a wrong secret", func(_ *OAuthClient, request *OAuthUserTokenRevokeRequest) {
		request.ClientSecret = "presented-s3cr3t"
	}, "Invalid client_secret")

	checkRejected("an empty secret for a confidential client", func(_ *OAuthClient, request *OAuthUserTokenRevokeRequest) {
		request.ClientSecret = ""
	}, "Invalid client_secret")

	checkRejected("a secret offered to a public client", func(client *OAuthClient, request *OAuthUserTokenRevokeRequest) {
		client.ClientSecret = ""
		request.ClientSecret = "presented-s3cr3t"
	}, "Invalid client_secret")

	checkRejected("a wrong ID is reported before a wrong secret", func(_ *OAuthClient, request *OAuthUserTokenRevokeRequest) {
		request.ClientID = "someone-else"
		request.ClientSecret = "presented-s3cr3t"
	}, "Invalid client_iD")
}
