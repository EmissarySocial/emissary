package model

import (
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestOAuthUserTokenRequest_Validate_OmitsSecrets requires that no rejection reports either
// the client's stored secret or the one the request presented
func TestOAuthUserTokenRequest_Validate_OmitsSecrets(t *testing.T) {

	// BUG-173: these errors attached both the client and the request, and each carries a secret.
	// Nothing calls Validate today, so this pins the rule before anything does.
	newClient := func() OAuthClient {
		client := NewOAuthClient()
		client.ClientSecret = "stored-s3cr3t"
		client.RedirectURIs = []string{"https://app.example.com/callback"}
		return client
	}

	// requireRejected fails unless the request is rejected with the message, carrying no secret
	requireRejected := func(t *testing.T, client OAuthClient, request OAuthUserTokenRequest, message string) {
		t.Helper()

		err := request.Validate(client)
		require.Equal(t, message, derp.Message(err))
		secretcheck.RequireAbsent(t, err, "stored-s3cr3t")
		secretcheck.RequireAbsent(t, err, "presented-s3cr3t")
	}

	t.Run("WrongClientID", func(t *testing.T) {
		client := newClient()
		requireRejected(t, client, OAuthUserTokenRequest{ClientID: "someone-else", ClientSecret: "presented-s3cr3t"}, "Invalid client_id")
	})

	t.Run("WrongClientSecret", func(t *testing.T) {
		client := newClient()
		requireRejected(t, client, OAuthUserTokenRequest{ClientID: client.ClientID.Hex(), ClientSecret: "presented-s3cr3t"}, "Invalid client_secret")
	})

	t.Run("WrongRedirectURI", func(t *testing.T) {
		client := newClient()
		client.ClientSecret = "presented-s3cr3t"
		requireRejected(t, client, OAuthUserTokenRequest{ClientID: client.ClientID.Hex(), ClientSecret: "presented-s3cr3t", RedirectURI: "https://evil.example.com"}, "Invalid redirect_uri")
	})
}

// TestNewOAuthUserTokenRequest confirms a new request is entirely empty.
func TestNewOAuthUserTokenRequest(t *testing.T) {
	require.Equal(t, OAuthUserTokenRequest{}, NewOAuthUserTokenRequest())
}

// TestOAuthUserTokenRequest_Scopes confirms the scope string is split, de-duplicated, and defaults to "read".
func TestOAuthUserTokenRequest_Scopes(t *testing.T) {

	// check defines one scope string and the scopes it yields
	check := func(name string, scope string, want []string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, OAuthUserTokenRequest{Scope: scope}.Scopes())
		})
	}

	check("an empty scope defaults to read", "", []string{"read"})
	check("whitespace alone defaults to read", " \t\n ", []string{"read"})
	check("commas alone default to read", ",,,", []string{"read"})
	check("a single scope", "write", []string{"write"})
	check("space-separated scopes", "read write follow", []string{"read", "write", "follow"})
	check("comma-separated scopes", "read,write,follow", []string{"read", "write", "follow"})
	check("mixed separators and repeated whitespace", "read,  write ,follow\tpush", []string{"read", "write", "follow", "push"})
	check("duplicates are removed, first one wins", "write read write read", []string{"write", "read"})
	check("colon scopes are kept whole", "read:accounts write:statuses", []string{"read:accounts", "write:statuses"})
	check("case is kept, so two spellings are two scopes", "Read read", []string{"Read", "read"})
}

// FuzzOAuthUserTokenRequest_Scopes confirms any scope string yields at least one scope, none empty or repeated.
func FuzzOAuthUserTokenRequest_Scopes(f *testing.F) {

	f.Add("")
	f.Add("read write follow")
	f.Add("read,write,,follow")
	f.Add(" \t\n ")
	f.Add("\xff \xfe,\xff")
	f.Add("read:accounts read:accounts")

	f.Fuzz(func(t *testing.T, scope string) {
		scopes := OAuthUserTokenRequest{Scope: scope}.Scopes()

		if len(scopes) == 0 {
			t.Fatalf("Scopes(%q) is empty", scope)
		}

		seen := map[string]bool{}

		for _, value := range scopes {
			if value == "" {
				t.Fatalf("Scopes(%q) contains an empty scope", scope)
			}

			if strings.ContainsAny(value, ", \t\n") {
				t.Fatalf("Scopes(%q) contains %q, which still has a separator", scope, value)
			}

			if seen[value] {
				t.Fatalf("Scopes(%q) repeats %q", scope, value)
			}

			seen[value] = true
		}
	})
}

// TestOAuthUserTokenRequest_Validate confirms each rule, and the defaults Validate writes into the request.
func TestOAuthUserTokenRequest_Validate(t *testing.T) {

	newClient := func() OAuthClient {
		client := NewOAuthClient()
		client.ClientSecret = "stored-s3cr3t"
		client.RedirectURIs = []string{"https://app.example.com/callback", "https://app.example.com/other"}
		client.Scopes = []string{"read", "write"}
		return client
	}

	// newRequest returns a request that the client above accepts
	newRequest := func(client OAuthClient) OAuthUserTokenRequest {
		return OAuthUserTokenRequest{
			GrantType:    "code",
			ClientID:     client.ClientID.Hex(),
			ClientSecret: "stored-s3cr3t",
			RedirectURI:  "https://app.example.com/other",
			Scope:        "write",
		}
	}

	t.Run("a complete request passes unchanged", func(t *testing.T) {
		client := newClient()
		request := newRequest(client)
		original := request

		require.NoError(t, request.Validate(client))
		require.Equal(t, original, request)
	})

	t.Run("the client URL is accepted as the client_id", func(t *testing.T) {
		client := newClient()
		client.ClientURL = "https://app.example.com/client.json"
		request := newRequest(client)
		request.ClientID = "https://app.example.com/client.json"

		require.NoError(t, request.Validate(client))
	})

	t.Run("an empty client_id matches a client that has no URL", func(t *testing.T) {

		// Looks wrong: an empty client_id equals the client's empty ClientURL, so the check passes.
		client := newClient()
		request := newRequest(client)
		request.ClientID = ""

		require.NoError(t, request.Validate(client))
	})

	t.Run("an empty client_id is refused when the client has a URL", func(t *testing.T) {
		client := newClient()
		client.ClientURL = "https://app.example.com/client.json"
		request := newRequest(client)
		request.ClientID = ""

		require.Equal(t, "Invalid client_id", derp.Message(request.Validate(client)))
	})

	t.Run("a client with no redirect URIs is an internal error", func(t *testing.T) {
		client := newClient()
		client.RedirectURIs = nil
		request := newRequest(client)

		err := request.Validate(client)
		require.Equal(t, "Client must have at least one redirect_uri", derp.Message(err))
		require.Equal(t, 500, derp.ErrorCode(err))
	})

	t.Run("an empty redirect_uri defaults to the client's first", func(t *testing.T) {
		client := newClient()
		request := newRequest(client)
		request.RedirectURI = ""

		require.NoError(t, request.Validate(client))
		require.Equal(t, "https://app.example.com/callback", request.RedirectURI)
	})

	t.Run("a redirect_uri must match exactly", func(t *testing.T) {
		client := newClient()

		for _, redirectURI := range []string{"https://app.example.com/callback/", "HTTPS://app.example.com/callback", "https://app.example.com/callback?x=1", " "} {
			request := newRequest(client)
			request.RedirectURI = redirectURI

			err := request.Validate(client)
			require.Equal(t, "Invalid redirect_uri", derp.Message(err), redirectURI)
			require.Equal(t, 400, derp.ErrorCode(err), redirectURI)
		}
	})

	t.Run("an empty scope defaults to every scope the client has", func(t *testing.T) {
		client := newClient()
		request := newRequest(client)
		request.Scope = ""

		require.NoError(t, request.Validate(client))
		require.Equal(t, "read write", request.Scope)
	})

	t.Run("a scope the client lacks is refused", func(t *testing.T) {
		client := newClient()
		request := newRequest(client)
		request.Scope = "read admin"

		err := request.Validate(client)
		require.Equal(t, "Invalid scope", derp.Message(err))
		require.Equal(t, 400, derp.ErrorCode(err))
	})

	t.Run("a client with no scopes refuses a request that names none", func(t *testing.T) {

		// Looks wrong: the empty scope falls back to "read", which a scopeless client does not have.
		client := newClient()
		client.Scopes = nil
		request := newRequest(client)
		request.Scope = ""

		require.Equal(t, "Invalid scope", derp.Message(request.Validate(client)))
		require.Empty(t, request.Scope)
	})

	t.Run("the grant type is kept when known and reset to code otherwise", func(t *testing.T) {
		client := newClient()

		expected := map[string]string{
			"code":               "code",
			"token":              "token",
			"":                   "code",
			"authorization_code": "code",
			"refresh_token":      "code",
			"CODE":               "code",
			"Token":              "code",
		}

		for grantType, want := range expected {
			request := newRequest(client)
			request.GrantType = grantType

			require.NoError(t, request.Validate(client), grantType)
			require.Equal(t, want, request.GrantType, "grant type %q", grantType)
		}
	})

	t.Run("a wrong client_id is reported before a wrong secret", func(t *testing.T) {
		client := newClient()
		request := newRequest(client)
		request.ClientID = "someone-else"
		request.ClientSecret = "presented-s3cr3t"

		require.Equal(t, "Invalid client_id", derp.Message(request.Validate(client)))
	})
}

// TestOAuthUserTokenRequest_Validate_ClientID refuses an empty client_id, even for a client whose
// ClientURL is empty, and accepts the client's own ID
func TestOAuthUserTokenRequest_Validate_ClientID(t *testing.T) {

	client := NewOAuthClient()
	client.ClientSecret = "s3cret"
	client.RedirectURIs = []string{"https://app.example.com/callback"}
	client.Scopes = []string{"read"}

	empty := OAuthUserTokenRequest{ClientSecret: "s3cret"}
	require.Equal(t, "Invalid client_id", derp.Message(empty.Validate(client)))

	own := OAuthUserTokenRequest{ClientID: client.ClientID.Hex(), ClientSecret: "s3cret"}
	require.NoError(t, own.Validate(client))

	noSecret := OAuthUserTokenRequest{ClientID: client.ClientID.Hex()}
	require.Equal(t, "Invalid client_secret", derp.Message(noSecret.Validate(client)))
}
