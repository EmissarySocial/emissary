package model

import (
	"strings"
	"testing"

	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
)

// TestOAuthClientSchema_Validate confirms the schema accepts a complete client and rejects bad values.
func TestOAuthClientSchema_Validate(t *testing.T) {

	s := schema.New(OAuthClientSchema())

	// newClient returns a client that passes validation
	newClient := func() OAuthClient {
		client := NewOAuthClient()
		client.Name = "My App"
		client.ClientURL = "https://app.example.com/client.json"
		client.RedirectURIs = []string{"https://app.example.com/callback", "myapp://callback"}
		client.Scopes = []string{"read", "write:statuses"}
		return client
	}

	// checkValid defines one change that still passes validation
	checkValid := func(name string, change func(*OAuthClient)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			client := newClient()
			change(&client)
			_, err := s.Validate(&client)
			require.NoError(t, err)
		})
	}

	// checkInvalid defines one change that fails validation
	checkInvalid := func(name string, change func(*OAuthClient)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			client := newClient()
			change(&client)
			_, err := s.Validate(&client)
			require.Error(t, err)
		})
	}

	checkValid("the baseline client", func(client *OAuthClient) {})
	checkValid("a name of exactly the maximum length", func(client *OAuthClient) {
		client.Name = strings.Repeat("a", OAuthClientNameMaxLength)
	})
	checkValid("a summary of exactly 256 bytes", func(client *OAuthClient) { client.Summary = strings.Repeat("a", 256) })
	checkValid("a scope of exactly 128 bytes", func(client *OAuthClient) { client.Scopes = []string{strings.Repeat("a", 128)} })
	checkValid("no redirect URIs and no scopes", func(client *OAuthClient) {
		client.RedirectURIs = sliceof.NewString()
		client.Scopes = sliceof.NewString()
	})

	checkInvalid("a missing name", func(client *OAuthClient) { client.Name = "" })
	checkInvalid("a name one byte over the maximum", func(client *OAuthClient) {
		client.Name = strings.Repeat("a", OAuthClientNameMaxLength+1)
	})
	checkInvalid("a summary of 257 bytes", func(client *OAuthClient) { client.Summary = strings.Repeat("a", 257) })
	checkInvalid("a scope of 129 bytes", func(client *OAuthClient) { client.Scopes = []string{"read", strings.Repeat("a", 129)} })
}

// TestOAuthClient_GetPointer confirms every editable field is exposed by pointer and server-set fields are not.
func TestOAuthClient_GetPointer(t *testing.T) {

	client := OAuthClient{
		ClientURL:    "clientUrl-value",
		Name:         "name-value",
		Summary:      "summary-value",
		IconURL:      "iconUrl-value",
		Website:      "website-value",
		RedirectURIs: sliceof.String{"redirect"},
		Scopes:       sliceof.String{"scope"},
	}

	for _, name := range []string{"clientUrl", "name", "summary", "iconUrl", "website"} {
		pointer, ok := client.GetPointer(name)
		require.True(t, ok, "name %q", name)

		value, isString := pointer.(*string)
		require.True(t, isString, "name %q", name)
		require.Equal(t, name+"-value", *value)

		// Writing through the pointer changes the client
		*value = name + "-changed"
	}

	require.Equal(t, "clientUrl-changed", client.ClientURL)
	require.Equal(t, "name-changed", client.Name)
	require.Equal(t, "summary-changed", client.Summary)
	require.Equal(t, "iconUrl-changed", client.IconURL)
	require.Equal(t, "website-changed", client.Website)

	pointer, ok := client.GetPointer("redirectUris")
	require.True(t, ok)
	require.Same(t, &client.RedirectURIs, pointer)

	pointer, ok = client.GetPointer("scopes")
	require.True(t, ok)
	require.Same(t, &client.Scopes, pointer)

	// The secret, the ID, and the Mastodon flag are never reachable through the schema
	for _, name := range []string{"", "clientId", "clientSecret", "mastodonApp", "Name", "redirectURIs", "unknown"} {
		pointer, ok := client.GetPointer(name)
		require.False(t, ok, "name %q", name)
		require.Nil(t, pointer, "name %q", name)
	}
}

// TestOAuthClient_GetStringOK confirms only "clientId" reads back as a string.
func TestOAuthClient_GetStringOK(t *testing.T) {

	client := OAuthClient{ClientID: objectID("0123456789abcdef01234567"), ClientSecret: "s3cr3t", Name: "App"}

	value, ok := client.GetStringOK("clientId")
	require.True(t, ok)
	require.Equal(t, "0123456789abcdef01234567", value)

	for _, name := range []string{"", "clientSecret", "name", "ClientID", "clientid", "unknown"} {
		value, ok := client.GetStringOK(name)
		require.False(t, ok, "name %q", name)
		require.Empty(t, value, "name %q", name)
	}
}

// TestOAuthClient_SetString confirms only "clientId" is settable, and only with valid hex.
func TestOAuthClient_SetString(t *testing.T) {

	const original = "111111111111111111111111"

	t.Run("clientId takes a valid hex value", func(t *testing.T) {
		client := OAuthClient{ClientID: objectID(original)}
		require.True(t, client.SetString("clientId", "aaaaaaaaaaaaaaaaaaaaaaaa"))
		require.Equal(t, "aaaaaaaaaaaaaaaaaaaaaaaa", client.ClientID.Hex())
	})

	t.Run("clientId refuses a malformed value and keeps what it had", func(t *testing.T) {
		for _, value := range []string{"", "abc", "zzzzzzzzzzzzzzzzzzzzzzzz", "aaaaaaaaaaaaaaaaaaaaaaaaaa", "\xff\xfe", "https://app.example.com"} {
			client := OAuthClient{ClientID: objectID(original)}
			require.False(t, client.SetString("clientId", value), "value %q", value)
			require.Equal(t, original, client.ClientID.Hex(), "value %q", value)
		}
	})

	t.Run("other names are refused", func(t *testing.T) {
		for _, name := range []string{"", "clientSecret", "name", "clientUrl", "mastodonApp", "unknown"} {
			client := OAuthClient{ClientID: objectID(original)}
			require.False(t, client.SetString(name, "aaaaaaaaaaaaaaaaaaaaaaaa"), "name %q", name)
			require.Equal(t, original, client.ClientID.Hex())
			require.Empty(t, client.ClientSecret)
			require.Empty(t, client.Name)
		}
	})
}
