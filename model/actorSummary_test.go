package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestActorSummary_UsernameOrID covers the three branches of UsernameOrID: a WebFinger-style handle
// built from PreferredUsername + the host parsed out of ID, else the URL, else the raw ID.
func TestActorSummary_UsernameOrID(t *testing.T) {

	// With a preferred username, build "@user@host" using the hostname parsed from the ID URL.
	withUsername := ActorSummary{
		ID:                "https://example.com/@sarah",
		PreferredUsername: "sarah",
	}
	require.Equal(t, "@sarah@example.com", withUsername.UsernameOrID())

	// Subdomain hosts are preserved.
	subdomain := ActorSummary{
		ID:                "https://social.example.com/users/bob",
		PreferredUsername: "bob",
	}
	require.Equal(t, "@bob@social.example.com", subdomain.UsernameOrID())

	// A username wins over a URL
	withBoth := ActorSummary{
		ID:                "https://example.com/users/sarah",
		PreferredUsername: "sarah",
		URL:               "https://example.com/@sarah",
	}
	require.Equal(t, "@sarah@example.com", withBoth.UsernameOrID())

	// Without a preferred username, fall back to the URL, such as a feed's website
	feed := ActorSummary{
		ID:  "https://feed.example/rss.xml",
		URL: "https://www.example.com/",
	}
	require.Equal(t, "https://www.example.com/", feed.UsernameOrID())

	// Without a preferred username or a URL, fall back to the raw ID.
	noUsername := ActorSummary{
		ID: "https://example.com/12345",
	}
	require.Equal(t, "https://example.com/12345", noUsername.UsernameOrID())
}

// TestActorSummary_Username confirms the short alias returns PreferredUsername verbatim.
func TestActorSummary_Username(t *testing.T) {
	actor := ActorSummary{PreferredUsername: "sarah"}
	require.Equal(t, "sarah", actor.Username())
}
