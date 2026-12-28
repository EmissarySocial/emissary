package service

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestOAuthUserToken_JWT_Lifetime gives a positive lifetime an expiry, leaves zero without one, and
// refuses a negative lifetime instead of minting a token that never expires
func TestOAuthUserToken_JWT_Lifetime(t *testing.T) {

	service, _ := newTestOAuthUserTokenService(t)

	// expiry returns the "exp" claim of a token, and whether it has one
	expiry := func(token string) (any, bool) {
		claims := jwt.MapClaims{}
		_, _, err := jwt.NewParser().ParseUnverified(token, claims)
		require.NoError(t, err)
		value, ok := claims["exp"]
		return value, ok
	}

	token, err := service.JWT(primitive.NewObjectID(), primitive.NewObjectID(), "read", time.Hour)
	require.NoError(t, err)
	_, ok := expiry(token)
	require.True(t, ok, "a positive lifetime expires")

	token, err = service.JWT(primitive.NewObjectID(), primitive.NewObjectID(), "read", 0)
	require.NoError(t, err)
	_, ok = expiry(token)
	require.False(t, ok, "zero never expires")

	token, err = service.JWT(primitive.NewObjectID(), primitive.NewObjectID(), "read", -time.Minute)
	require.Error(t, err, "a negative lifetime is refused")
	require.Empty(t, token)
}
