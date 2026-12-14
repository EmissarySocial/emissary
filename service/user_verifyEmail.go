package service

import (
	"crypto/subtle"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/convert"
	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/gommon/random"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// VerifyEmailDuration is how long a verify-email link stays valid
const VerifyEmailDuration = 24 * time.Hour

// verifyEmailClaimUserID is the claim that names the User a verify-email link is for.
// It is not "sub", which steranko reads as a session (BUG-303)
const verifyEmailClaimUserID = "VE"

// verifyEmailClaimAddress is the claim that carries the normalized address the link was mailed to
const verifyEmailClaimAddress = "VA"

// verifyEmailClaimCode is the claim that carries the link's one-time code
const verifyEmailClaimCode = "VN"

// verifyEmailCodeLength is the number of random characters in a verify-email code
const verifyEmailCodeLength = 32

// QueryByUsernameOrEmail returns every User the provided identifier names: the one User with
// that username, or every User with that email address
func (service *User) QueryByUsernameOrEmail(session data.Session, identifier string) ([]model.User, error) {

	const location = "service.User.QueryByUsernameOrEmail"

	if identifier == "" {
		return []model.User{}, nil
	}

	// A username names exactly one User
	user := model.NewUser()
	err := service.LoadByUsername(session, identifier, &user)

	if err == nil {
		return []model.User{user}, nil
	}

	if !derp.IsNotFound(err) {
		return nil, derp.Wrap(err, location, "Loading User by username")
	}

	// RULE: Several Users may share one address, and each is told separately (BUG-006025 T1)
	result, err := service.Query(session, exp.Equal("emailAddress", identifier), option.CaseSensitive(false))

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading Users by email address")
	}

	return result, nil
}

// SendVerifyEmail mails the User a link that proves they own their current email address.
// Each link carries a new one-time code, so only the newest link works.
func (service *User) SendVerifyEmail(session data.Session, user *model.User) error {

	const location = "service.User.SendVerifyEmail"

	if user.EmailAddress == "" {
		return derp.BadRequest(location, "User has no email address to verify", user.UserID)
	}

	// RULE: Every request makes a new code, which replaces any earlier link (BUG-006186)
	user.VerifyEmailCode = random.String(verifyEmailCodeLength)

	if err := service.Save(session, user, "Sent Verify-Email Link"); err != nil {
		return derp.Wrap(err, location, "Saving verify-email code", user.UserID)
	}

	token, err := service.jwtService.NewToken(verifyEmailClaims(user, time.Now().Add(VerifyEmailDuration)))

	if err != nil {
		return derp.Wrap(err, location, "Creating verify-email token", user.UserID)
	}

	if err := service.emailService.SendVerifyEmail(user, token); err != nil {
		return derp.Wrap(err, location, "Sending verify-email", user.UserID)
	}

	return nil
}

// LoadVerifyEmailToken returns the User that a verify-email link names, when the link is still good.
// It changes nothing, so a page may call it on GET.
func (service *User) LoadVerifyEmailToken(session data.Session, tokenString string) (model.User, error) {

	const location = "service.User.LoadVerifyEmailToken"

	// The error never carries the token, which is a credential
	link, err := service.parseVerifyEmailToken(tokenString)

	if err != nil {
		return model.User{}, derp.Wrap(err, location, "Parsing verify-email token")
	}

	user := model.NewUser()

	if err := service.LoadByID(session, link.userID, &user); err != nil {
		return model.User{}, derp.Wrap(err, location, "Loading User", link.userID)
	}

	if err := checkVerifyEmailLink(&user, link); err != nil {
		return model.User{}, derp.Wrap(err, location, "Checking verify-email link", link.userID)
	}

	return user, nil
}

// ConsumeVerifyEmailToken uses up a verify-email link and records the proof it carries.
// It refuses a caller who is not signed in as the User the link names.
func (service *User) ConsumeVerifyEmailToken(session data.Session, tokenString string, signedInUserID primitive.ObjectID) (model.User, error) {

	const location = "service.User.ConsumeVerifyEmailToken"

	user, err := service.LoadVerifyEmailToken(session, tokenString)

	if err != nil {
		return model.User{}, derp.Wrap(err, location, "Loading verify-email link")
	}

	if err := consumeVerifyEmail(&user, signedInUserID); err != nil {
		return model.User{}, derp.Wrap(err, location, "Using verify-email link", user.UserID)
	}

	if err := service.Save(session, &user, "Verified Email Address"); err != nil {
		return model.User{}, derp.Wrap(err, location, "Saving User", user.UserID)
	}

	return user, nil
}

// verifyEmailLink is what a parsed verify-email token carries
type verifyEmailLink struct {
	userID       primitive.ObjectID
	emailAddress string
	code         string
}

// parseVerifyEmailToken checks a verify-email token's signature and expiry, and returns what it carries
func (service *User) parseVerifyEmailToken(tokenString string) (verifyEmailLink, error) {

	const location = "service.User.parseVerifyEmailToken"

	claims := jwt.MapClaims{}

	if err := service.jwtService.ParseToken(tokenString, &claims); err != nil {
		return verifyEmailLink{}, derp.Wrap(err, location, "Invalid verify-email token")
	}

	userID, err := primitive.ObjectIDFromHex(convert.String(claims[verifyEmailClaimUserID]))

	if err != nil {
		return verifyEmailLink{}, derp.Unauthorized(location, "Verify-email token names no User")
	}

	link := verifyEmailLink{
		userID:       userID,
		emailAddress: convert.String(claims[verifyEmailClaimAddress]),
		code:         convert.String(claims[verifyEmailClaimCode]),
	}

	if link.emailAddress == "" {
		return verifyEmailLink{}, derp.Unauthorized(location, "Verify-email token names no address", userID)
	}

	// A link sent before links carried a code cannot be used up, so it is refused
	if link.code == "" {
		return verifyEmailLink{}, derp.Unauthorized(location, "Verify-email token carries no code", userID)
	}

	return link, nil
}

// verifyEmailClaims builds the JWT claims that a verify-email link carries
func verifyEmailClaims(user *model.User, expires time.Time) jwt.MapClaims {
	return jwt.MapClaims{
		"exp":                   expires.Unix(),
		verifyEmailClaimUserID:  user.UserID.Hex(),
		verifyEmailClaimAddress: model.NormalizeEmailAddress(user.EmailAddress),
		verifyEmailClaimCode:    user.VerifyEmailCode,
	}
}

// checkVerifyEmailLink refuses a link that is not the User's newest, or whose address the User has changed
func checkVerifyEmailLink(user *model.User, link verifyEmailLink) error {

	const location = "service.checkVerifyEmailLink"

	// RULE: The link proves the mailbox it was sent to, and nothing else.  A User who changed
	// their address after the link went out has not proved the new one (BUG-006025)
	if !user.HasEmailAddress(link.emailAddress) {
		return derp.Unauthorized(location, "Email address has changed since this link was sent", user.UserID)
	}

	// RULE: Only the newest unused link works (BUG-006186)
	if user.VerifyEmailCode == "" {
		return derp.Unauthorized(location, "This link has been used or replaced", user.UserID)
	}

	if subtle.ConstantTimeCompare([]byte(user.VerifyEmailCode), []byte(link.code)) != 1 {
		return derp.Unauthorized(location, "This link has been used or replaced", user.UserID)
	}

	return nil
}

// consumeVerifyEmail marks the User's address verified and uses up their link, but only for the User themself
func consumeVerifyEmail(user *model.User, signedInUserID primitive.ObjectID) error {

	// RULE: Only the account that asked may confirm, so a link opened by the mailbox's owner,
	// or a scanner, cannot give that address to someone else's account (BUG-006186)
	if signedInUserID.IsZero() || (signedInUserID != user.UserID) {
		return derp.Forbidden("service.consumeVerifyEmail", "Sign in as this User to verify their email address", user.UserID)
	}

	user.VerifyEmailCode = ""
	user.MarkEmailVerified()
	return nil
}
