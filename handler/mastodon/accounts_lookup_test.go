package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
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

// TestLookupAcct drops the leading "@" that Mastodon leaves off a looked-up handle
func TestLookupAcct(t *testing.T) {
	require.Equal(t, "nobody@example.social", lookupAcct("@nobody@example.social"))
	require.Equal(t, "nobody@example.social", lookupAcct(" nobody@example.social "))
}

// TestLookupRemoteActor answers 404 for an account that cannot be loaded or is not an actor
func TestLookupRemoteActor(t *testing.T) {

	// Step 1: A remote server that refuses the request with its own 401
	refused := func(string) (streams.Document, error) {
		return streams.Document{}, derp.Unauthorized("test", "Remote server refused")
	}

	_, err := lookupRemoteActor("nobody@example.social", refused)
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err), "an unknown account is a 404, never the remote server's 401")

	// Step 2: An address that holds a post, not an actor
	post := func(string) (streams.Document, error) {
		return streams.NewDocument(mapof.Any{"id": "https://example.social/posts/1", "type": "Note"}), nil
	}

	_, err = lookupRemoteActor("https://example.social/posts/1", post)
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))

	// Step 3: An actor is returned as it was loaded
	actor := func(string) (streams.Document, error) {
		return streams.NewDocument(mapof.Any{"id": "https://example.social/users/ann", "type": "Person"}), nil
	}

	document, err := lookupRemoteActor("ann@example.social", actor)
	require.NoError(t, err)
	require.Equal(t, "https://example.social/users/ann", document.ID())

	// Ann was home after all
}
