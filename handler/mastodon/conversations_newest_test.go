package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestNewestConversations keeps a newer sent-only conversation ahead of older received ones
func TestNewestConversations(t *testing.T) {

	received := []model.Notification{
		message("https://a.example.com/@ann", "from-ann", 200, false),
		message("https://b.example.com/@bo", "from-bo", 100, false),
	}

	// A message sent to a third person, newer than anything received
	sentOnly := []sentMessage{sent("https://c.example.com/@cy", "to-cy", 300)}

	groups := newestConversations(received, sentOnly, 2)
	require.Len(t, groups, 2)
	require.Equal(t, "https://c.example.com/@cy", groups[0].ActorURL, "the newest conversation is never crowded out")
	require.Equal(t, "https://a.example.com/@ann", groups[1].ActorURL)

	// Fewer conversations than the limit are all kept, newest first
	require.Len(t, newestConversations(received, sentOnly, 20), 3)
	require.Empty(t, newestConversations(nil, nil, 20))
}
