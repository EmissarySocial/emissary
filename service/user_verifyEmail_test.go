package service

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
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
	user.VerifyEmailCode = "code-1"

	claims := verifyEmailClaims(&user, time.Unix(12345, 0))

	require.Equal(t, user.UserID.Hex(), claims[verifyEmailClaimUserID])
	require.Equal(t, "alice@example.com", claims[verifyEmailClaimAddress])
	require.Equal(t, "code-1", claims[verifyEmailClaimCode])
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
	user.VerifyEmailCode = "code-1"

	token, err := service.jwtService.NewToken(verifyEmailClaims(&user, time.Now().Add(time.Hour)))
	require.NoError(t, err)

	link, err := service.parseVerifyEmailToken(token)
	require.NoError(t, err)
	require.Equal(t, user.UserID, link.userID)
	require.Equal(t, "alice@example.com", link.emailAddress)
	require.Equal(t, "code-1", link.code)
}

// TestParseVerifyEmailToken_Refusals pins that an expired, altered, or incomplete token is refused as a
// client error, so the handler shows the "link no longer works" page instead of filing a report
func TestParseVerifyEmailToken_Refusals(t *testing.T) {

	service := newVerifyEmailTestService()

	user := model.NewUser()
	user.EmailAddress = "alice@example.com"
	user.VerifyEmailCode = "code-1"

	// Expired
	expired, err := service.jwtService.NewToken(verifyEmailClaims(&user, time.Now().Add(-time.Minute)))
	require.NoError(t, err)
	_, err = service.parseVerifyEmailToken(expired)
	require.Error(t, err)
	require.True(t, derp.IsClientError(err))

	// Altered
	token, err := service.jwtService.NewToken(verifyEmailClaims(&user, time.Now().Add(time.Hour)))
	require.NoError(t, err)
	_, err = service.parseVerifyEmailToken(token + "x")
	require.Error(t, err)
	require.True(t, derp.IsClientError(err))

	// Names no User
	claims := verifyEmailClaims(&user, time.Now().Add(time.Hour))
	delete(claims, verifyEmailClaimUserID)
	token, err = service.jwtService.NewToken(claims)
	require.NoError(t, err)
	_, err = service.parseVerifyEmailToken(token)
	require.Error(t, err)
	require.True(t, derp.IsClientError(err))

	// Names no address
	claims = verifyEmailClaims(&user, time.Now().Add(time.Hour))
	delete(claims, verifyEmailClaimAddress)
	token, err = service.jwtService.NewToken(claims)
	require.NoError(t, err)
	_, err = service.parseVerifyEmailToken(token)
	require.Error(t, err)
	require.True(t, derp.IsClientError(err))

	// Carries no code, as a link sent before codes existed (BUG-006186)
	claims = verifyEmailClaims(&user, time.Now().Add(time.Hour))
	delete(claims, verifyEmailClaimCode)
	token, err = service.jwtService.NewToken(claims)
	require.NoError(t, err)
	_, err = service.parseVerifyEmailToken(token)
	require.Error(t, err)
	require.True(t, derp.IsClientError(err))
}

// TestCheckVerifyEmailLink pins that a link proves only the address it was mailed to, and only while
// it is the User's newest unused link
func TestCheckVerifyEmailLink(t *testing.T) {

	newUser := func() model.User {
		user := model.NewUser()
		user.EmailAddress = "Alice@Example.com"
		user.VerifyEmailCode = "code-1"
		return user
	}

	tests := []struct {
		name   string
		change func(user *model.User, link *verifyEmailLink)
		valid  bool
	}{
		{name: "newest link, address in any case", change: func(*model.User, *verifyEmailLink) {}, valid: true},
		{name: "address changed after the link went out", change: func(user *model.User, _ *verifyEmailLink) { user.EmailAddress = "guest@example.com" }},
		{name: "link already used", change: func(user *model.User, _ *verifyEmailLink) { user.VerifyEmailCode = "" }},
		{name: "replaced by a newer link", change: func(user *model.User, _ *verifyEmailLink) { user.VerifyEmailCode = "code-2" }},
		{name: "empty code on both sides", change: func(user *model.User, link *verifyEmailLink) { user.VerifyEmailCode = ""; link.code = "" }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {

			user := newUser()
			link := verifyEmailLink{userID: user.UserID, emailAddress: "alice@example.com", code: "code-1"}
			test.change(&user, &link)

			err := checkVerifyEmailLink(&user, link)

			if test.valid {
				require.NoError(t, err)
				return
			}

			require.Error(t, err)
			require.True(t, derp.IsUnauthorized(err))
		})
	}
}

// TestCheckVerifyEmailLink_ChangesNothing pins that checking a link, as a GET does, records no proof
// and uses up nothing (BUG-006186)
func TestCheckVerifyEmailLink_ChangesNothing(t *testing.T) {

	user := model.NewUser()
	user.EmailAddress = "alice@example.com"
	user.VerifyEmailCode = "code-1"

	link := verifyEmailLink{userID: user.UserID, emailAddress: "alice@example.com", code: "code-1"}

	require.NoError(t, checkVerifyEmailLink(&user, link))
	require.False(t, user.HasVerifiedEmail())
	require.Equal(t, "code-1", user.VerifyEmailCode)
}

// TestConsumeVerifyEmail pins that only the link's own User, signed in, can use it, and that using it
// records the proof and clears the code (BUG-006186)
func TestConsumeVerifyEmail(t *testing.T) {

	newUser := func() model.User {
		user := model.NewUser()
		user.EmailAddress = "guest@example.com"
		user.VerifyEmailCode = "code-1"
		return user
	}

	// Nobody signed in: a mail scanner, or the mailbox's owner
	user := newUser()
	err := consumeVerifyEmail(&user, primitive.NilObjectID)
	require.True(t, derp.IsForbidden(derp.Wrap(err, "test", "wrapped")))
	require.False(t, user.HasVerifiedEmail())
	require.Equal(t, "code-1", user.VerifyEmailCode)

	// Signed in as someone else
	user = newUser()
	err = consumeVerifyEmail(&user, primitive.NewObjectID())
	require.True(t, derp.IsForbidden(err))
	require.False(t, user.HasVerifiedEmail())
	require.Equal(t, "code-1", user.VerifyEmailCode)

	// Signed in as the link's own User
	user = newUser()
	require.NoError(t, consumeVerifyEmail(&user, user.UserID))
	require.True(t, user.HasVerifiedEmail())
	require.Equal(t, "", user.VerifyEmailCode)

	// RULE: The same link is refused once it is used
	link := verifyEmailLink{userID: user.UserID, emailAddress: "guest@example.com", code: "code-1"}
	require.True(t, derp.IsUnauthorized(checkVerifyEmailLink(&user, link)))
}

// TestVerifyEmailClaims_CarryCode pins that a minted link carries the User's current code, so a
// second send makes the first link fail (BUG-006186)
func TestVerifyEmailClaims_CarryCode(t *testing.T) {

	service := newVerifyEmailTestService()

	user := model.NewUser()
	user.EmailAddress = "alice@example.com"

	user.VerifyEmailCode = "first"
	firstToken, err := service.jwtService.NewToken(verifyEmailClaims(&user, time.Now().Add(time.Hour)))
	require.NoError(t, err)

	user.VerifyEmailCode = "second"

	firstLink, err := service.parseVerifyEmailToken(firstToken)
	require.NoError(t, err)
	require.True(t, derp.IsUnauthorized(checkVerifyEmailLink(&user, firstLink)))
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

	_, err = otherService.parseVerifyEmailToken(token)
	require.Error(t, err)
}
