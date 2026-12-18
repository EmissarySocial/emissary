package service

import (
	"testing"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

// TestSignVAPIDToken_AudienceAndSubject names the push service's origin and adds "mailto:" only once
func TestSignVAPIDToken_AudienceAndSubject(t *testing.T) {

	private, _, err := webpush.GenerateVAPIDKeys()
	require.NoError(t, err)

	claims := func(endpoint string, subscriber string) jwt.MapClaims {
		token, err := signVAPIDToken(endpoint, subscriber, private)
		require.NoError(t, err)

		parsed, _, err := jwt.NewParser().ParseUnverified(token, jwt.MapClaims{})
		require.NoError(t, err)
		return parsed.Claims.(jwt.MapClaims)
	}

	bare := claims("https://push.example/send/abc", "admin@example.com")
	require.Equal(t, "https://push.example", bare["aud"])
	require.Equal(t, "mailto:admin@example.com", bare["sub"])

	require.Equal(t, "mailto:admin@example.com", claims("https://push.example/x", "mailto:admin@example.com")["sub"], "never mailto: twice")
	require.Equal(t, "https://example.com", claims("https://push.example/x", "https://example.com")["sub"], "an https subject is kept")
}

// TestSignVAPIDToken_RefusesEndpointWithoutHost refuses an endpoint whose audience would be "://"
func TestSignVAPIDToken_RefusesEndpointWithoutHost(t *testing.T) {

	private, _, err := webpush.GenerateVAPIDKeys()
	require.NoError(t, err)

	for _, endpoint := range []string{"/send/abc", "push.example/send", ""} {
		_, err := signVAPIDToken(endpoint, "admin@example.com", private)
		require.Error(t, err, endpoint)
	}
}
