package mastodon

import (
	"testing"

	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// TestSameDomain ignores case and ports, and tells IPv6 hosts apart
func TestSameDomain(t *testing.T) {
	require.True(t, sameDomain("Example.com", "example.com:443"))
	require.True(t, sameDomain("[2001:db8::1]:8443", "[2001:db8::1]"))
	require.False(t, sameDomain("[2001:db8::1]", "[2001:db8::2]"), "two IPv6 servers are different servers")
	require.False(t, sameDomain("a.example", "b.example"))
}

// TestRemoteReactorAccount_Acct names an account by its username when acct is missing, and refuses one with no name
func TestRemoteReactorAccount_Acct(t *testing.T) {

	account := object.Account{URL: "https://remote.example/@ann", Username: "ann"}

	result, ok := remoteReactorAccount(account, "remote.example", "emissary.example")
	require.True(t, ok)
	require.Equal(t, "ann@remote.example", result.Acct)

	account.Username = ""
	_, ok = remoteReactorAccount(account, "remote.example", "emissary.example")
	require.False(t, ok, "never shown as @remote.example")
}
