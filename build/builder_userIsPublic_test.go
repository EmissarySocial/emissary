package build

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestBuilders_UserIsPublic tells the inbox, settings, and Conversations templates whether
// their User's profile is public, or must be shown the hidden-profile notice (BUG-159)
func TestBuilders_UserIsPublic(t *testing.T) {

	user := model.NewUser()

	inbox := Inbox{_user: &user}
	settings := Settings{_user: &user}
	conversations := Conversations{_user: &user}

	require.False(t, inbox.UserIsPublic(), "a new User starts hidden")
	require.False(t, settings.UserIsPublic())
	require.False(t, conversations.UserIsPublic())

	user.IsPublic = true

	require.True(t, inbox.UserIsPublic())
	require.True(t, settings.UserIsPublic())
	require.True(t, conversations.UserIsPublic())
}
