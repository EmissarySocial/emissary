package mastodon

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestApplicationScopes splits scopes on any whitespace, and defaults to "read" as Mastodon does
func TestApplicationScopes(t *testing.T) {

	require.Equal(t, []string{"read", "write"}, applicationScopes("read write"))
	require.Equal(t, []string{"read", "write", "push"}, applicationScopes("  read  write\tpush "), "no empty scope from extra spaces")
	require.Equal(t, []string{"read"}, applicationScopes(""), "no scopes means read")
	require.Equal(t, []string{"read"}, applicationScopes("   "))
}

// TestApplicationRedirectURIs accepts one URI, or several on separate lines
func TestApplicationRedirectURIs(t *testing.T) {

	require.Equal(t, []string{"urn:ietf:wg:oauth:2.0:oob"}, applicationRedirectURIs("urn:ietf:wg:oauth:2.0:oob"))
	require.Equal(t,
		[]string{"icecubesapp://", "https://app.example/callback"},
		applicationRedirectURIs("icecubesapp://\nhttps://app.example/callback"),
	)
	require.Equal(t, []string{"a://b", "c://d"}, applicationRedirectURIs("a://b\r\n\r\nc://d\n"), "blank lines and Windows line ends are ignored")
	require.Empty(t, applicationRedirectURIs(""))
}
