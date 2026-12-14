package model

import (
	"testing"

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
