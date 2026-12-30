package mastodon

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestHasWebHost accepts only a value that parses as a URL and names a host
func TestHasWebHost(t *testing.T) {
	require.True(t, hasWebHost("https://remote.example/posts/1"))
	require.False(t, hasWebHost(""), "empty")
	require.False(t, hasWebHost("/posts/1"), "path only")
	require.False(t, hasWebHost("mailto:user@remote.example"), "no host")
	require.False(t, hasWebHost("https://remote.example/%zz"), "does not parse")
}
