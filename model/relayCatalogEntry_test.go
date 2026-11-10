package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRelayCatalogEntry_Host reads the hostname out of the inbox URL
func TestRelayCatalogEntry_Host(t *testing.T) {

	require.Equal(t, "relay.example", RelayCatalogEntry{Inbox: "https://relay.example/inbox"}.Host())
	require.Equal(t, "", RelayCatalogEntry{}.Host())
	require.Equal(t, "", RelayCatalogEntry{Inbox: "://not a url"}.Host())
}

// TestRelayCatalogEntry_PolicyLabel pins the words the Relays page shows for each policy
func TestRelayCatalogEntry_PolicyLabel(t *testing.T) {

	table := map[string]string{
		RelayPolicyOpen:      "Open to all",
		RelayPolicyApproval:  "Operator approves each site",
		RelayPolicyAllowlist: "Ask the operator first",
		RelayPolicyUnknown:   "Policy not stated",
		"":                   "Policy not stated",
		"something-new":      "Policy not stated",
	}

	for policy, expected := range table {
		require.Equal(t, expected, RelayCatalogEntry{Policy: policy}.PolicyLabel(), "policy %q", policy)
	}
}
