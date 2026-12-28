package service

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestRefreshGrant_SigningFailureKeepsSecret leaves the stored refresh secret unchanged when the access token cannot be signed
func TestRefreshGrant_SigningFailureKeepsSecret(t *testing.T) {

	service, session := newTestOAuthUserTokenService(t)
	grant := persistTestGrant(t, service, session)
	issueTestTokens(t, service, session, &grant)

	_, _, secret1, err := model.ParseRefreshToken(grant.RefreshToken)
	require.NoError(t, err)

	// A JWT service with no hostname refuses to sign
	broken := JWT{}
	service.jwtService = &broken

	require.Error(t, service.RefreshGrant(session, &grant, 1, secret1, ""))

	// The stored grant still accepts the client's current secret
	stored := model.NewOAuthUserToken()
	require.NoError(t, service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, &stored))
	require.Equal(t, 1, stored.Generation, "the rotation was not saved")
	require.Equal(t, model.RefreshMatchCurrent, stored.ClassifyRefresh(1, secret1, time.Now(), model.OAuthRefreshGracePeriod))
}
