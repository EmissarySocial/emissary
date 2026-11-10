package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestRelayCatalogSnapshot_Find returns the entry for a listed inbox, and nothing for any other string
func TestRelayCatalogSnapshot_Find(t *testing.T) {

	listed := model.RelayCatalogEntry{Inbox: "https://b.example/inbox", Software: "aoderelay", Sites: 20}

	snapshot := RelayCatalogSnapshot{Entries: []model.RelayCatalogEntry{
		{Inbox: "https://a.example/inbox", Sites: 30},
		listed,
	}}

	entry, found := snapshot.Find("https://b.example/inbox")
	require.True(t, found)
	require.Equal(t, listed, entry)

	// Matching is exact, so a trailing slash or a different case is a different relay
	for _, inboxURL := range []string{"", "https://b.example/inbox/", "HTTPS://B.EXAMPLE/INBOX", "https://c.example/inbox"} {
		entry, found = snapshot.Find(inboxURL)
		require.False(t, found, inboxURL)
		require.Empty(t, entry, inboxURL)
	}

	// An empty catalog lists nothing
	_, found = RelayCatalogSnapshot{}.Find("https://a.example/inbox")
	require.False(t, found)
}
