package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestUserHost keeps the scheme, a custom port and IPv6 brackets from the profile URL
func TestUserHost(t *testing.T) {

	for profileURL, expected := range map[string]string{
		"https://example.com/@alice":         "https://example.com",
		"http://localhost:8080/@alice":       "http://localhost:8080",
		"https://[2001:db8::1]:8443/@alice":  "https://[2001:db8::1]:8443",
		"https://social.example:4443/@alice": "https://social.example:4443",
	} {
		user := NewUser()
		user.ProfileURL = profileURL
		require.Equal(t, expected, user.Host(), profileURL)
		require.Equal(t, expected+"/@me/sse/inbox", user.ActivityPubSSEEndpoint_Inbox(), "the SSE address uses the same origin")
	}
}
