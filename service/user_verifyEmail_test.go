package service

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// newVerifyEmailTestService returns a User service that can mint and parse verify-email tokens
func newVerifyEmailTestService() *User {

	jwtService := newTestJWT(mockdb.New())

	return &User{jwtService: &jwtService}
}

// TestVerifyEmailClaims pins the shape of a verify-email token: it names the User and the normalized
// address under claims that steranko does not read as a session, and never carries "sub" (BUG-303)
func TestVerifyEmailClaims(t *testing.T) {

	user := model.NewUser()
	user.EmailAddress = " Alice@Example.com "

	claims := verifyEmailClaims(&user, time.Unix(12345, 0))

	require.Equal(t, user.UserID.Hex(), claims[verifyEmailClaimUserID])
	require.Equal(t, "alice@example.com", claims[verifyEmailClaimAddress])
	require.Equal(t, int64(12345), claims["exp"])
	require.NotContains(t, claims, "sub")
	require.NotContains(t, claims, "U")
	require.NotContains(t, claims, "I")
}

// TestParseVerifyEmailToken_RoundTrip pins that a minted token parses back to the same User and address
func TestParseVerifyEmailToken_RoundTrip(t *testing.T) {

	service := newVerifyEmailTestService()

	user := model.NewUser()
	user.EmailAddress = "Alice@Example.com"

	token, err := service.jwtService.NewToken(verifyEmailClaims(&user, time.Now().Add(time.Hour)))
	require.NoError(t, err)

	userID, emailAddress, err := service.parseVerifyEmailToken(token)
	require.NoError(t, err)
	require.Equal(t, user.UserID, userID)
	require.Equal(t, "alice@example.com", emailAddress)
}

// TestParseVerifyEmailToken_Refusals pins that an expired, altered, or incomplete token is refused as a
// client error, so the handler shows the "link no longer works" page instead of filing a report
func TestParseVerifyEmailToken_Refusals(t *testing.T) {

	service := newVerifyEmailTestService()

	user := model.NewUser()
	user.EmailAddress = "alice@example.com"

	// Expired
	expired, err := service.jwtService.NewToken(verifyEmailClaims(&user, time.Now().Add(-time.Minute)))
	require.NoError(t, err)
	_, _, err = service.parseVerifyEmailToken(expired)
	require.Error(t, err)
	require.True(t, derp.IsClientError(err))

	// Altered
	token, err := service.jwtService.NewToken(verifyEmailClaims(&user, time.Now().Add(time.Hour)))
	require.NoError(t, err)
	_, _, err = service.parseVerifyEmailToken(token + "x")
	require.Error(t, err)
	require.True(t, derp.IsClientError(err))

	// Names no User
	claims := verifyEmailClaims(&user, time.Now().Add(time.Hour))
	delete(claims, verifyEmailClaimUserID)
	token, err = service.jwtService.NewToken(claims)
	require.NoError(t, err)
	_, _, err = service.parseVerifyEmailToken(token)
	require.Error(t, err)
	require.True(t, derp.IsClientError(err))

	// Names no address
	claims = verifyEmailClaims(&user, time.Now().Add(time.Hour))
	delete(claims, verifyEmailClaimAddress)
	token, err = service.jwtService.NewToken(claims)
	require.NoError(t, err)
	_, _, err = service.parseVerifyEmailToken(token)
	require.Error(t, err)
	require.True(t, derp.IsClientError(err))
}

// TestApplyVerifiedEmail pins that a link proves only the address it was mailed to
func TestApplyVerifiedEmail(t *testing.T) {

	user := model.NewUser()
	user.EmailAddress = "Alice@Example.com"

	// The address the link was mailed to, in any case
	require.NoError(t, applyVerifiedEmail(&user, "alice@example.com"))
	require.True(t, user.HasVerifiedEmail())

	// An address changed after the link went out
	user = model.NewUser()
	user.EmailAddress = "guest@example.com"
	err := applyVerifiedEmail(&user, "mallory@example.com")
	require.Error(t, err)
	require.True(t, derp.IsUnauthorized(err))
	require.False(t, user.HasVerifiedEmail())
	require.Equal(t, "", user.VerifiedEmailAddress)
}

// TestApplyNewPasswordReset_NewCodeForEachRequest verifies that a second request never keeps the
// first code, so a code mailed to one address cannot prove a later one (BUG-006025)
func TestApplyNewPasswordReset_NewCodeForEachRequest(t *testing.T) {

	user := model.NewUser()
	user.EmailAddress = "member@example.com"

	// The first request mails a code to the member's own address
	applyNewPasswordReset(&user, model.PasswordResetDurationReset)
	firstCode := user.PasswordReset.AuthCode

	require.NotEmpty(t, firstCode)
	require.True(t, user.PasswordReset.IsActive())
	require.True(t, user.PasswordReset.WasSentTo("member@example.com"))

	// The member changes their address to someone else's, and asks again while the first code is active
	user.EmailAddress = "guest@example.com"
	applyNewPasswordReset(&user, model.PasswordResetDurationReset)

	// RULE: The code they already hold is gone, and the new one went only to the new address
	require.NotEqual(t, firstCode, user.PasswordReset.AuthCode)
	require.True(t, user.PasswordReset.WasSentTo("guest@example.com"))
	require.False(t, user.PasswordReset.WasSentTo("member@example.com"))
}

// TestParseVerifyEmailToken_OtherDomain pins BUG-305: a verify-email link works only on the domain that sent it
func TestParseVerifyEmailToken_OtherDomain(t *testing.T) {

	service := newVerifyEmailTestService()

	user := model.NewUser()
	user.EmailAddress = "alice@example.com"

	token, err := service.jwtService.NewToken(verifyEmailClaims(&user, time.Now().Add(time.Hour)))
	require.NoError(t, err)

	other := NewJWT(service.jwtService.getDatabase, nil, service.jwtService.getMasterKey, otherJWTHostname, otherDomainID)
	otherService := &User{jwtService: &other}

	_, _, err = otherService.parseVerifyEmailToken(token)
	require.Error(t, err)
}
