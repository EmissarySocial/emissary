package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestOAuthClient_AllowsScope allows only registered scopes, or any scope for a client that registered none
func TestOAuthClient_AllowsScope(t *testing.T) {

	client := NewOAuthClient()
	require.True(t, client.AllowsScope("read"), "a client with no registered scopes allows any scope")

	client.Scopes = append(client.Scopes, "read", "write:statuses")
	require.True(t, client.AllowsScope("read"))
	require.True(t, client.AllowsScope("write:statuses"))
	require.False(t, client.AllowsScope("admin:write"))
	require.False(t, client.AllowsScope("write"), "a parent scope is not granted by a narrower one")
}
