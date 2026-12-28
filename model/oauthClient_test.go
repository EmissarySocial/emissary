package model

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
)

// TestOAuthClientSchema returns the rosetta schema that describes a TestOAuthClient
func TestOAuthClientSchema(t *testing.T) {

	client := NewOAuthClient()
	s := schema.New(OAuthClientSchema())

	table := []tableTestItem{
		{"clientId", "123456781234567812345678", nil},
		// note: "clientSecret" is intentionally NOT on the schema surface (set via direct field access only).
		{"clientUrl", "https://example.com/client", nil},
		{"name", "My App", nil},
		{"summary", "A test OAuth client", nil},
		{"website", "https://example.com", nil},
		{"redirectUris.0", "https://example.com/callback", nil},
		{"redirectUris.1", "https://example.com/callback2", nil},
		{"scopes.0", "read", nil},
		{"scopes.1", "write", nil},
		// note: "iconUrl" is a virtual/url field and is omitted from the round-trip table.
	}

	tableTest_Schema(t, &s, &client, table)
}

// TestOAuthClient_IsConfidential verifies that a client counts as confidential only when it stores a secret
func TestOAuthClient_IsConfidential(t *testing.T) {

	t.Run("client with a secret is confidential", func(t *testing.T) {
		client := OAuthClient{ClientSecret: "topsecret"}
		require.True(t, client.IsConfidential())
	})

	t.Run("client without a secret is public", func(t *testing.T) {
		client := OAuthClient{ClientSecret: ""}
		require.False(t, client.IsConfidential())
	})
}

// TestOAuthClient_ValidateSecret verifies secret checking for both confidential and public clients
func TestOAuthClient_ValidateSecret(t *testing.T) {

	// --- Confidential client (a secret is stored) ---
	confidential := OAuthClient{ClientSecret: "topsecret"}

	t.Run("correct secret is accepted", func(t *testing.T) {
		require.Nil(t, confidential.ValidateSecret("topsecret"))
	})

	t.Run("wrong secret is rejected", func(t *testing.T) {
		require.NotNil(t, confidential.ValidateSecret("guess"))
	})

	t.Run("empty secret is rejected", func(t *testing.T) {
		require.NotNil(t, confidential.ValidateSecret(""))
	})

	// --- Public client (no secret stored): the reported bypass ---
	// An empty supplied secret must NEVER satisfy an empty stored secret.
	public := OAuthClient{ClientSecret: ""}

	t.Run("public client: empty secret is rejected (the bug)", func(t *testing.T) {
		require.NotNil(t, public.ValidateSecret(""))
	})

	t.Run("public client: any secret is rejected", func(t *testing.T) {
		require.NotNil(t, public.ValidateSecret("anything"))
	})
}

// TestOAuthClient_Toot verifies the Mastodon Application carries the redirect URIs and scopes that clients read back
func TestOAuthClient_Toot(t *testing.T) {

	client := NewOAuthClient()
	client.Name = "IceCubesApp"
	client.RedirectURIs = []string{"icecubesapp://", "https://example.com/callback"}
	client.Scopes = []string{"read", "write"}

	application := client.Toot()
	require.Equal(t, []string{"icecubesapp://", "https://example.com/callback"}, application.RedirectURIs)
	require.Equal(t, "icecubesapp://\nhttps://example.com/callback", application.RedirectURI)
	require.Equal(t, []string{"read", "write"}, application.Scopes)
}

// TestOAuthClient_MastodonAPIClientJSON confirms the flag is stored under "mastodonApp" and kept off the schema
func TestOAuthClient_MastodonAPIClientJSON(t *testing.T) {

	client := NewOAuthClient()
	client.MastodonAPIClient = true

	encoded, err := json.Marshal(client)
	require.Nil(t, err)
	require.Contains(t, string(encoded), `"mastodonApp":true`)

	_, onSchema := client.GetPointer("mastodonApp")
	require.False(t, onSchema)
}

// TestOAuthClient_AllowsRedirectURI verifies that a client may redirect to what it lists, and that a URL
// client listing nothing may redirect to its own origin and nowhere else
func TestOAuthClient_AllowsRedirectURI(t *testing.T) {

	registered := NewOAuthClient()
	registered.RedirectURIs = append(registered.RedirectURIs, "https://app.example.com/callback", "urn:ietf:wg:oauth:2.0:oob")

	listed := NewOAuthClient()
	listed.ClientURL = "https://app.example.com/client.json"
	listed.RedirectURIs = append(listed.RedirectURIs, "https://app.example.com/callback")

	unlisted := NewOAuthClient()
	unlisted.ClientURL = "https://fed.brid.gy/"

	ported := NewOAuthClient()
	ported.ClientURL = "http://localhost:8080/client.json"

	allows := func(client OAuthClient, redirectURI string, expected bool, reason string) {
		t.Helper()
		require.Equal(t, expected, client.AllowsRedirectURI(redirectURI), "%s: %q", reason, redirectURI)
	}

	// A registered client matches its list exactly, and nothing else
	allows(registered, "https://app.example.com/callback", true, "listed")
	allows(registered, "urn:ietf:wg:oauth:2.0:oob", true, "listed out-of-band")
	allows(registered, "https://app.example.com/other", false, "same origin, but a registered client")
	allows(registered, "", false, "empty")

	// A URL client that publishes a list is held to it
	allows(listed, "https://app.example.com/callback", true, "listed")
	allows(listed, "https://app.example.com/other", false, "same origin, but not listed")

	// A URL client that lists nothing may use its own origin (IndieAuth §4.2.2)
	allows(unlisted, "https://fed.brid.gy/oauth/indieauth/finish", true, "Bridgy Fed's callback")
	allows(unlisted, "https://FED.brid.gy/finish?state=1", true, "host in another case, with a query")
	allows(unlisted, "HTTPS://fed.brid.gy/finish", true, "scheme in another case")
	allows(unlisted, "https://fed.brid.gy:443/finish", true, "the default port written out")
	allows(unlisted, "http://fed.brid.gy/finish", false, "another scheme")
	allows(unlisted, "https://fed.brid.gy:8443/finish", false, "another port")
	allows(unlisted, "https://evil.example/finish", false, "another host")
	allows(unlisted, "https://fed.brid.gy.evil.example/finish", false, "a host that starts the same")
	allows(unlisted, "https://evil.example@fed.brid.gy/finish", false, "credentials")
	allows(unlisted, "https://fed.brid.gy/finish#token", false, "a fragment")
	allows(unlisted, "/finish", false, "relative")
	allows(unlisted, "javascript:alert(1)", false, "script")
	allows(unlisted, "", false, "empty")

	// A port in the client_id must match, and so must its absence
	allows(ported, "http://localhost:8080/callback", true, "same port")
	allows(ported, "http://localhost/callback", false, "default port")
}

// FuzzAllowsRedirectURI requires a client to send a User only to an address it lists, or, when it lists none,
// to its own host, with no fragment and no credentials
func FuzzAllowsRedirectURI(f *testing.F) {

	const clientURL = "https://client.example.com/"

	f.Add(clientURL, "", "https://client.example.com/callback")
	f.Add(clientURL, "", "https://evil.example.com/callback")
	f.Add(clientURL, "", "https://client.example.com@evil.example.com/")
	f.Add(clientURL, "", "https://user@client.example.com/")
	f.Add(clientURL, "", "https://client.example.com/#fragment")
	f.Add(clientURL, "", "http://client.example.com/callback")
	f.Add(clientURL, "", "https://client.example.com:443/callback")
	f.Add(clientURL, "", "https://CLIENT.example.com/callback")
	f.Add(clientURL, "", "https://client.example.com.evil.example/")
	f.Add(clientURL, "", `https://client.example.com\@evil.example.com/`)
	f.Add(clientURL, "", "//client.example.com/callback")
	f.Add("", "https://registered.example.com/callback", "https://registered.example.com/callback")
	f.Add(clientURL, "https://client.example.com/listed", "https://client.example.com/other")

	f.Fuzz(func(t *testing.T, clientURL string, listed string, redirectURI string) {

		client := NewOAuthClient()
		client.ClientURL = clientURL

		if listed != "" {
			client.RedirectURIs = append(client.RedirectURIs, listed)
		}

		allowed := client.AllowsRedirectURI(redirectURI)

		// RULE: There is no redirect to an empty address
		if redirectURI == "" {
			require.False(t, allowed)
			return
		}

		// RULE: A published list is matched exactly, and nothing else is allowed
		if listed != "" {
			require.Equal(t, redirectURI == listed, allowed)
			return
		}

		// RULE: A registered client that lists nothing allows nothing
		if clientURL == "" {
			require.False(t, allowed)
			return
		}

		if !allowed {
			return
		}

		// RULE: The origin fallback stays on the client's own host, with no fragment and no credentials
		require.NotContains(t, redirectURI, "#")

		redirect, err := url.Parse(redirectURI)
		require.NoError(t, err)
		require.Nil(t, redirect.User)

		origin, err := url.Parse(clientURL)
		require.NoError(t, err)

		require.NotEmpty(t, redirect.Hostname())
		require.True(t, strings.EqualFold(origin.Hostname(), redirect.Hostname()), "%q is not on %q", redirectURI, clientURL)
		require.True(t, strings.EqualFold(origin.Scheme, redirect.Scheme), "%q changes the scheme of %q", redirectURI, clientURL)
	})
}

// TestNewOAuthClient confirms a new client has a fresh ID and empty, non-nil lists.
func TestNewOAuthClient(t *testing.T) {

	first := NewOAuthClient()
	second := NewOAuthClient()

	require.False(t, first.ClientID.IsZero())
	require.NotEqual(t, first.ClientID, second.ClientID)
	require.NotNil(t, first.RedirectURIs)
	require.Empty(t, first.RedirectURIs)
	require.NotNil(t, first.Scopes)
	require.Empty(t, first.Scopes)
	require.False(t, first.MastodonAPIClient)
	require.False(t, first.IsConfidential())
}

// TestOAuthClient_ID confirms ID returns the hex form of the ClientID.
func TestOAuthClient_ID(t *testing.T) {
	require.Equal(t, "0123456789abcdef01234567", OAuthClient{ClientID: objectID("0123456789abcdef01234567")}.ID())
	require.Equal(t, "000000000000000000000000", OAuthClient{}.ID())
}

// TestOAuthClient_Toot_ClientID confirms the Application reports the client URL as its ID when there is one.
func TestOAuthClient_Toot_ClientID(t *testing.T) {

	client := OAuthClient{
		ClientID:     objectID("0123456789abcdef01234567"),
		ClientSecret: "s3cr3t",
		Name:         "App",
		Website:      "https://app.example.com",
	}

	// Without a URL, the hex ID serves as both ID and client_id
	application := client.Toot()
	require.Equal(t, "0123456789abcdef01234567", application.ID)
	require.Equal(t, "0123456789abcdef01234567", application.ClientID)
	require.Equal(t, "s3cr3t", application.ClientSecret)
	require.Equal(t, "App", application.Name)
	require.Equal(t, "https://app.example.com", application.Website)
	require.Empty(t, application.RedirectURI)

	// With a URL, client_id is the URL while ID stays the hex value
	client.ClientURL = "https://app.example.com/client.json"
	application = client.Toot()
	require.Equal(t, "0123456789abcdef01234567", application.ID)
	require.Equal(t, "https://app.example.com/client.json", application.ClientID)
}

// TestIsSameOrigin confirms two URLs share an origin only when scheme, host and effective port all match.
func TestIsSameOrigin(t *testing.T) {

	// check defines one client/redirect pair and whether they share an origin
	check := func(name string, clientID string, redirectURI string, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, isSameOrigin(clientID, redirectURI))
		})
	}

	check("identical URLs", "https://a.example/", "https://a.example/", true)
	check("different paths", "https://a.example/client.json", "https://a.example/deep/callback?x=1", true)
	check("host case is ignored", "https://A.Example/", "https://a.eXAMPLE/cb", true)
	check("scheme case is ignored", "HTTP://a.example/", "http://a.example/cb", true)
	check("http default port on the client", "http://a.example:80/", "http://a.example/cb", true)
	check("https default port on the redirect", "https://a.example/", "https://a.example:443/cb", true)
	check("an IPv6 host with matching ports", "http://[::1]:8080/", "http://[::1]:8080/cb", true)
	check("a custom scheme with a host and no ports", "myapp://callback/", "myapp://callback/done", true)

	check("a different scheme", "https://a.example/", "http://a.example/", false)
	check("a different host", "https://a.example/", "https://b.example/", false)
	check("a subdomain", "https://a.example/", "https://www.a.example/", false)
	check("a different port", "https://a.example:8443/", "https://a.example/", false)
	check("https on the http default port", "https://a.example:80/", "https://a.example/", false)
	check("a fragment on the redirect", "https://a.example/", "https://a.example/#x", false)
	check("an empty fragment on the redirect", "https://a.example/", "https://a.example/#", false)
	check("credentials on the redirect", "https://a.example/", "https://user:pass@a.example/", false)
	check("an empty username on the redirect", "https://a.example/", "https://@a.example/", false)
	check("a client with no host", "myapp:callback", "myapp:callback", false)
	check("two empty strings", "", "", false)
	check("a relative client", "/client", "/client", false)
	check("a client that does not parse", "%zz", "https://a.example/", false)
	check("a client with an unclosed IPv6 bracket", "http://[::1/", "http://[::1]/", false)
	check("a redirect that does not parse", "https://a.example/", "https://a.example/%zz", false)
	check("a redirect with a control character", "https://a.example/", "https://a.example/\x00", false)

	// Credentials on the client URL are ignored; only the redirect is checked for them
	check("credentials on the client only", "https://user@a.example/", "https://a.example/cb", true)
}

// TestEffectivePort confirms an explicit port wins, and http/https fall back to their defaults.
func TestEffectivePort(t *testing.T) {

	// check defines one URL and its effective port
	check := func(name string, value string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			parsed, err := url.Parse(value)
			require.NoError(t, err)
			require.Equal(t, want, effectivePort(parsed))
		})
	}

	check("http defaults to 80", "http://a.example/", "80")
	check("https defaults to 443", "https://a.example/", "443")
	check("an upper case scheme still gets its default", "HTTPS://a.example/", "443")
	check("an explicit port wins", "https://a.example:8443/", "8443")
	check("an explicit port on another scheme", "ftp://a.example:21/", "21")
	check("an IPv6 host with a port", "http://[::1]:9000/", "9000")
	check("another scheme has no default", "ftp://a.example/", "")
	check("a custom scheme has no default", "myapp://callback", "")
	check("a relative URL has no port", "/path", "")
	check("an empty URL has no port", "", "")

	// A zero URL is safe to pass
	require.Equal(t, "", effectivePort(&url.URL{}))
}
