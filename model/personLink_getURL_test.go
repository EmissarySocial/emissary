package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPersonLink_GetURL returns each URL property as a parsed URL, and nil for any other name
func TestPersonLink_GetURL(t *testing.T) {

	person := PersonLink{
		ProfileURL: "https://remote.example/@alice",
		InboxURL:   "https://remote.example/@alice/inbox",
		IconURL:    "https://remote.example/media/alice.png",
	}

	require.Equal(t, "https://remote.example/@alice", person.GetURL("profileUrl").String())
	require.Equal(t, "https://remote.example/@alice/inbox", person.GetURL("inboxUrl").String())
	require.Equal(t, "https://remote.example/media/alice.png", person.GetURL("iconUrl").String())

	require.Nil(t, person.GetURL("name"), "only the three URL properties are served")
	require.Nil(t, person.GetURL("userId"))
}
