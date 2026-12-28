package model

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRemoteStatusID_RoundTrip(t *testing.T) {

	postURL := "https://infosec.exchange/users/vmcall/statuses/117304046356952753"
	encoded := EncodeRemoteStatusID(postURL)

	require.NotContains(t, encoded, "/")

	decoded, ok := DecodeRemoteStatusID(encoded)
	require.True(t, ok)
	require.Equal(t, postURL, decoded)
}

func TestRemoteStatusID_RejectsOtherIDs(t *testing.T) {

	for _, id := range []string{"", "6ab03bc05a17f37157bf5d2f", "u_" + EncodeRemoteStatusID("https://example.com/a")[2:], "p_!!!", "p_" + "bm90LWEtdXJs"} {
		_, ok := DecodeRemoteStatusID(id)
		require.False(t, ok, id)
	}
}

// TestRemoteAccountID_RoundTrip confirms an actor URL survives encoding into a slash-free ID and back.
func TestRemoteAccountID_RoundTrip(t *testing.T) {

	// check defines one actor URL that must round trip
	check := func(name string, actorURL string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			encoded := EncodeRemoteAccountID(actorURL)

			require.True(t, strings.HasPrefix(encoded, "u_"))
			require.NotContains(t, encoded, "/")
			require.NotContains(t, encoded, "=")

			decoded, ok := DecodeRemoteAccountID(encoded)
			require.True(t, ok)
			require.Equal(t, actorURL, decoded)
		})
	}

	check("a Mastodon actor", "https://mastodon.social/users/alice")
	check("a URL with a query and fragment", "https://example.com/@bob?x=1&y=2#frag")
	check("a URL with a port", "http://localhost:8080/@carol")
	check("a URL with unicode in the path", "https://example.com/@dévé")
	check("a very long URL", "https://example.com/"+strings.Repeat("a", 10_000))
	check("an acct URI", "acct:alice@example.com")
}

// TestEncodeRemoteAccountID confirms the encoded form is the prefix plus unpadded URL-safe base64.
func TestEncodeRemoteAccountID(t *testing.T) {
	require.Equal(t, "u_", EncodeRemoteAccountID(""))
	require.Equal(t, "u_aHR0cHM6Ly9hLmI", EncodeRemoteAccountID("https://a.b"))
	require.Equal(t, "u_Pz4_Pg", EncodeRemoteAccountID("?>?>"), "the URL-safe alphabet uses _ in place of /")
}

// TestEncodeRemoteStatusID confirms the encoded form is the prefix plus unpadded URL-safe base64.
func TestEncodeRemoteStatusID(t *testing.T) {
	require.Equal(t, "p_", EncodeRemoteStatusID(""))
	require.Equal(t, "p_aHR0cHM6Ly9hLmI", EncodeRemoteStatusID("https://a.b"))
}

// TestDecodeRemoteAccountID_Rejects confirms every ID that is not an encoded absolute URL is refused.
func TestDecodeRemoteAccountID_Rejects(t *testing.T) {

	// checkRejected defines one ID that must not decode
	checkRejected := func(name string, id string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			decoded, ok := DecodeRemoteAccountID(id)
			require.False(t, ok)
			require.Empty(t, decoded)
		})
	}

	raw := func(value string) string {
		return "u_" + base64.RawURLEncoding.EncodeToString([]byte(value))
	}

	checkRejected("an empty string", "")
	checkRejected("a local hex ID", "6ab03bc05a17f37157bf5d2f")
	checkRejected("the prefix alone", "u_")
	checkRejected("a status ID prefix", EncodeRemoteStatusID("https://example.com/a"))
	checkRejected("an upper case prefix", "U_aHR0cHM6Ly9hLmI")
	checkRejected("characters outside the base64 alphabet", "u_!!!")
	checkRejected("padded base64", "u_aHR0cHM6Ly9hLmI=")
	checkRejected("standard base64 alphabet", "u_Pz4/Pg")
	checkRejected("a relative path", raw("/users/alice"))
	checkRejected("a bare word", raw("not-a-url"))
	checkRejected("a protocol-relative URL", raw("//example.com/users/alice"))
	checkRejected("a URL that does not parse", raw("://missing-scheme"))
	checkRejected("a URL that contains a control character", raw("https://example.com/\x00"))
	checkRejected("leading whitespace", raw(" https://example.com/"))
}

// TestDecodeRemoteAccountID_AcceptsAnyScheme pins that any absolute URL decodes, whatever its scheme.
func TestDecodeRemoteAccountID_AcceptsAnyScheme(t *testing.T) {

	// Looks wrong: nothing limits the scheme, so "javascript:" and "mailto:" decode as actor URLs.
	for _, value := range []string{"mailto:alice@example.com", "javascript:alert(1)", "x:", "https:"} {
		decoded, ok := DecodeRemoteAccountID(EncodeRemoteAccountID(value))
		require.True(t, ok, value)
		require.Equal(t, value, decoded)
	}
}

// TestDecodeRemoteStatusID_Rejects confirms a status ID that is not an encoded absolute URL is refused.
func TestDecodeRemoteStatusID_Rejects(t *testing.T) {

	raw := func(value string) string {
		return "p_" + base64.RawURLEncoding.EncodeToString([]byte(value))
	}

	for _, id := range []string{"p_", "P_aHR0cHM6Ly9hLmI", "p_aHR0cHM6Ly9hLmI=", raw("/relative"), raw("://missing-scheme"), raw("https://example.com/\x7f"), EncodeRemoteAccountID("https://example.com/a")} {
		decoded, ok := DecodeRemoteStatusID(id)
		require.False(t, ok, id)
		require.Empty(t, decoded, id)
	}
}

// TestRemoteActorAccount confirms the username and acct are derived from the last segment of the profile URL.
func TestRemoteActorAccount(t *testing.T) {

	// check defines one profile URL and the username/acct expected from it
	check := func(name string, profileURL string, label string, wantUsername string, wantAcct string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			account := RemoteActorAccount(profileURL, label, "https://cdn.example/icon.png", time.Unix(1_700_000_000, 0), "https://local.example")

			require.Equal(t, wantUsername, account.Username)
			require.Equal(t, wantAcct, account.Acct)
			require.Equal(t, EncodeRemoteAccountID(profileURL), account.ID)
			require.Equal(t, profileURL, account.URL)
			require.Equal(t, label, account.DisplayName)
		})
	}

	check("a Mastodon-style @handle path", "https://mastodon.social/@alice", "Alice A.", "alice", "alice@mastodon.social")
	check("a /users/ path", "https://example.com/users/bob", "Bob", "bob", "bob@example.com")
	check("a trailing slash is ignored", "https://example.com/users/bob/", "Bob", "bob", "bob@example.com")
	check("a deep path uses only the last segment", "https://example.com/a/b/c/d", "Label", "d", "d@example.com")
	check("the port stays in the acct", "https://example.com:8443/users/carol", "Carol", "carol", "carol@example.com:8443")
	check("a query string is not part of the name", "https://example.com/@dave?tab=posts", "Dave", "dave", "dave@example.com")
	check("only one leading @ is removed", "https://example.com/@@erin", "Erin", "@erin", "@erin@example.com")
	check("an upper case host is kept as written", "https://EXAMPLE.com/@Frank", "Frank", "Frank", "Frank@EXAMPLE.com")
	check("a unicode name", "https://example.com/@jos%C3%A9", "José", "josé", "josé@example.com")

	// Looks wrong: an escaped slash is decoded before the path is split, so it starts a new segment.
	check("an escaped slash splits the name", "https://example.com/users/a%2Fb", "AB", "b", "b@example.com")

	check("a bare host falls back to the label", "https://example.com", "Example", "Example", "Example")
	check("a root path falls back to the label", "https://example.com/", "Example", "Example", "Example")
	check("a lone @ falls back to the label", "https://example.com/@", "Example", "Example", "Example")
	check("an empty URL falls back to the label", "", "Nobody", "Nobody", "Nobody")
	check("a relative URL falls back to the label", "/users/alice", "Alice", "Alice", "Alice")
	check("an unparseable URL falls back to the label", "://bad", "Bad", "Bad", "Bad")
	check("a hostless URL falls back to the label", "mailto:alice@example.com", "Alice", "Alice", "Alice")
	check("an empty URL and an empty label leave both empty", "", "", "", "")
}

// TestRemoteActorAccount_Images confirms a missing icon falls back to the local default, and a real one is kept.
func TestRemoteActorAccount_Images(t *testing.T) {

	created := time.Unix(1_700_000_000, 0)

	withIcon := RemoteActorAccount("https://example.com/@a", "A", "https://cdn.example/a.png", created, "https://local.example")
	require.Equal(t, "https://cdn.example/a.png", withIcon.Avatar)
	require.Equal(t, "https://cdn.example/a.png", withIcon.AvatarStatic)
	require.Equal(t, "https://local.example"+MastodonDefaultHeaderPath, withIcon.Header)
	require.Equal(t, "https://local.example"+MastodonDefaultHeaderPath, withIcon.HeaderStatic)

	withoutIcon := RemoteActorAccount("https://example.com/@a", "A", "", created, "https://local.example")
	require.Equal(t, "https://local.example"+MastodonDefaultAvatarPath, withoutIcon.Avatar)
	require.Equal(t, "https://local.example"+MastodonDefaultAvatarPath, withoutIcon.AvatarStatic)
}

// TestRemoteActorAccount_CreatedAt confirms a real date is kept and a zero date becomes the current time.
func TestRemoteActorAccount_CreatedAt(t *testing.T) {

	created := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
	account := RemoteActorAccount("https://example.com/@a", "A", "", created, "")
	require.Equal(t, "2020-05-06T07:08:09.000Z", account.CreatedAt)

	// A zero date is replaced by "now", so the result falls between two readings of the clock
	before := time.Now().Add(-time.Second)
	account = RemoteActorAccount("https://example.com/@a", "A", "", time.Time{}, "")
	after := time.Now().Add(time.Second)

	parsed, err := time.Parse(mastodonDateFormat, account.CreatedAt)
	require.NoError(t, err)
	require.True(t, parsed.After(before) && parsed.Before(after), "created at %s", account.CreatedAt)
}

// FuzzRemoteAccountID confirms encode/decode round trips an absolute URL and refuses everything else.
func FuzzRemoteAccountID(f *testing.F) {

	f.Add("https://mastodon.social/users/alice")
	f.Add("")
	f.Add("/relative")
	f.Add("://bad")
	f.Add("mailto:a@b.c")
	f.Add("https://example.com/\x00")
	f.Add("\xff\xfe")
	f.Add("u_aHR0cHM6Ly9hLmI")

	f.Fuzz(func(t *testing.T, value string) {

		// Encoding then decoding returns the value, and succeeds only for an absolute URL
		parsed, err := url.Parse(value)
		wantOK := (err == nil) && parsed.IsAbs()

		for _, pair := range []struct {
			encode func(string) string
			decode func(string) (string, bool)
		}{
			{EncodeRemoteAccountID, DecodeRemoteAccountID},
			{EncodeRemoteStatusID, DecodeRemoteStatusID},
		} {
			decoded, ok := pair.decode(pair.encode(value))

			if ok != wantOK {
				t.Fatalf("decode(encode(%q)) ok = %v, want %v", value, ok, wantOK)
			}

			if ok && decoded != value {
				t.Fatalf("decode(encode(%q)) = %q", value, decoded)
			}

			if !ok && decoded != "" {
				t.Fatalf("a refused ID returned %q", decoded)
			}
		}

		// Decoding arbitrary input never panics, and whatever it accepts is an absolute URL
		for _, decode := range []func(string) (string, bool){DecodeRemoteAccountID, DecodeRemoteStatusID} {
			if decoded, ok := decode(value); ok {
				if parsed, err := url.Parse(decoded); err != nil || !parsed.IsAbs() {
					t.Fatalf("decode(%q) accepted %q, which is not an absolute URL", value, decoded)
				}
			}
		}
	})
}

// FuzzRemoteActorAccount confirms any profile URL and label build an account without panic.
func FuzzRemoteActorAccount(f *testing.F) {

	f.Add("https://mastodon.social/@alice", "Alice", "https://cdn.example/a.png", "https://local.example")
	f.Add("", "", "", "")
	f.Add("https://example.com/@", "label", "", "host")
	f.Add("https://example.com/users/a%2Fb", "AB", "", "")
	f.Add("://bad", "Bad", "", "")
	f.Add("https://example.com////", "\xff", "", "")

	f.Fuzz(func(t *testing.T, profileURL string, label string, iconURL string, host string) {

		account := RemoteActorAccount(profileURL, label, iconURL, time.Time{}, host)

		if account.ID != EncodeRemoteAccountID(profileURL) {
			t.Fatalf("ID %q does not encode %q", account.ID, profileURL)
		}

		if account.Avatar == "" || account.AvatarStatic == "" || account.Header == "" || account.HeaderStatic == "" {
			t.Fatalf("an image is empty for %q", profileURL)
		}

		// A username taken from the URL is one path segment; only the label fallback may contain a slash
		if (account.Username != label) && strings.Contains(account.Username, "/") {
			t.Fatalf("username %q contains a slash, but label is %q", account.Username, label)
		}
	})
}

// TestIsWebURL accepts only http and https addresses with a host, which is all an actor can be
func TestIsWebURL(t *testing.T) {

	tests := []struct {
		value    string
		expected bool
	}{
		{"https://example.com/@alice", true},
		{"http://example.com/users/alice", true},
		{"https://[2001:db8::1]:8443/users/alice", true},
		{"javascript:alert(1)", false},
		{"mailto:alice@example.com", false},
		{"file:///etc/passwd", false},
		{"data:text/html,<script>alert(1)</script>", false},
		{"ftp://example.com/alice", false},
		{"https:///no-host", false},
		{"https:opaque", false},
		{"/users/alice", false},
		{"alice@example.com", false},
		{"", false},
		{"https://exa mple.com/%zz", false},
	}

	for _, test := range tests {
		require.Equal(t, test.expected, IsWebURL(test.value), test.value)
	}
}

// TestDecodeRemoteIDs_OnlyWebURLs decodes encoded IDs that hold web addresses, and refuses
// any other scheme a client could pack into one
func TestDecodeRemoteIDs_OnlyWebURLs(t *testing.T) {

	// Web addresses round-trip through both encodings
	actorURL := "https://example.com/users/alice"

	decoded, ok := DecodeRemoteAccountID(EncodeRemoteAccountID(actorURL))
	require.True(t, ok)
	require.Equal(t, actorURL, decoded)

	decoded, ok = DecodeRemoteStatusID(EncodeRemoteStatusID(actorURL + "/statuses/1"))
	require.True(t, ok)
	require.Equal(t, actorURL+"/statuses/1", decoded)

	// Any other scheme is refused, however it was encoded
	for _, value := range []string{"javascript:alert(1)", "mailto:alice@example.com", "file:///etc/passwd", "https:///no-host"} {

		_, ok := DecodeRemoteAccountID(EncodeRemoteAccountID(value))
		require.False(t, ok, value)

		_, ok = DecodeRemoteStatusID(EncodeRemoteStatusID(value))
		require.False(t, ok, value)
	}
}
