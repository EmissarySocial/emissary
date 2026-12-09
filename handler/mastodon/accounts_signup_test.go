package mastodon

import (
	"net/http"
	"testing"

	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestSignupRefusal_RegistrationOpen confirms an open Domain refuses with a 403 that points to its registration form
func TestSignupRefusal_RegistrationOpen(t *testing.T) {

	err := signupRefusal(true, "https://example.com")
	require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
	require.Contains(t, derp.Message(err), "https://example.com/register")
}

// TestSignupRefusal_RegistrationClosed confirms a closed Domain refuses with a 403 and no link
func TestSignupRefusal_RegistrationClosed(t *testing.T) {

	err := signupRefusal(false, "https://example.com")
	require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
	require.Equal(t, "Signup is not allowed on this domain", derp.Message(err))
}
