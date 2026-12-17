package mastodon

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestLocalLookupUsername reads a bare username as local, and anything with a domain or a URL as remote
func TestLocalLookupUsername(t *testing.T) {

	for acct, expected := range map[string]string{"alice": "alice", "@alice": "alice", " @alice ": "alice"} {
		username, isLocal := localLookupUsername(acct)
		require.True(t, isLocal, acct)
		require.Equal(t, expected, username, acct)
	}

	for _, acct := range []string{"alice@remote.example", "@alice@remote.example", "https://remote.example/@alice", "", "@", "acct:alice"} {
		_, isLocal := localLookupUsername(acct)
		require.False(t, isLocal, acct)
	}
}
