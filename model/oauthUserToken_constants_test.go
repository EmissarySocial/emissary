package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestOAuthUserTokenConstants pins the scope names, the out-of-band URI, and every token lifetime.
func TestOAuthUserTokenConstants(t *testing.T) {

	require.Equal(t, "activitypub_account_portability", OAuthUserTokenScopeActivityPubPortability)
	require.Equal(t, "profile", OAuthUserTokenScopeProfile)
	require.Equal(t, "email", OAuthUserTokenScopeEmail)
	require.Equal(t, "urn:ietf:wg:oauth:2.0:oob", OAuthRedirectURIOutOfBand)
	require.Equal(t, "redirect_uri", oauthUserTokenDataRedirectURI)

	require.Equal(t, time.Hour, OAuthAccessTokenLifetime)
	require.Equal(t, time.Duration(0), OAuthMastodonAppTokenLifetime)
	require.Equal(t, 5*time.Minute, OAuthRefreshGracePeriod)
	require.Equal(t, 10*time.Minute, OAuthCodeLifetime)

	// A code must outlive the grace window, or a slow client could never redeem it
	require.Greater(t, OAuthCodeLifetime, OAuthRefreshGracePeriod)
}
