package build

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestSettings_HasPassword tells the password form whether to ask for the current password
func TestSettings_HasPassword(t *testing.T) {

	user := model.NewUser()
	settings := Settings{_user: &user}
	require.False(t, settings.HasPassword(), "a User who registered by email has no password yet")

	user.Password = "$2a$12$existing-hash-value"
	require.True(t, settings.HasPassword())
}
