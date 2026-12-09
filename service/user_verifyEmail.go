package service

import (
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/convert"
	"github.com/golang-jwt/jwt/v5"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// VerifyEmailDuration is how long a verify-email link stays valid
const VerifyEmailDuration = 24 * time.Hour

// verifyEmailClaimUserID is the claim that names the User a verify-email link is for.
// It is not "sub", which steranko reads as a session (BUG-303)
const verifyEmailClaimUserID = "VE"

// verifyEmailClaimAddress is the claim that carries the normalized address the link was mailed to
const verifyEmailClaimAddress = "VA"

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

// SendVerifyEmail mails the User a link that proves they own their current email address
func (service *User) SendVerifyEmail(session data.Session, user *model.User) error {

	const location = "service.User.SendVerifyEmail"

	if user.EmailAddress == "" {
		return derp.BadRequest(location, "User has no email address to verify", user.UserID)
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

// VerifyEmailToken records the proof that a verify-email link carries, and returns the User it names.
// It refuses a link whose address the User has changed since the link was sent.
func (service *User) VerifyEmailToken(session data.Session, tokenString string) (model.User, error) {

	const location = "service.User.VerifyEmailToken"

	// The error never carries the token, which is a credential
	userID, emailAddress, err := service.parseVerifyEmailToken(tokenString)

	if err != nil {
		return model.User{}, derp.Wrap(err, location, "Parsing verify-email token")
	}

	user := model.NewUser()

	if err := service.LoadByID(session, userID, &user); err != nil {
		return model.User{}, derp.Wrap(err, location, "Loading User", userID)
	}

	if err := applyVerifiedEmail(&user, emailAddress); err != nil {
		return model.User{}, derp.Wrap(err, location, "Verifying email address", userID)
	}

	if err := service.Save(session, &user, "Verified Email Address"); err != nil {
		return model.User{}, derp.Wrap(err, location, "Saving User", userID)
	}

	return user, nil
}

// parseVerifyEmailToken checks a verify-email token's signature and expiry, and returns the
// UserID and the address it carries
func (service *User) parseVerifyEmailToken(tokenString string) (primitive.ObjectID, string, error) {

	const location = "service.User.parseVerifyEmailToken"

	claims := jwt.MapClaims{}

	if err := service.jwtService.ParseToken(tokenString, &claims); err != nil {
		return primitive.NilObjectID, "", derp.Wrap(err, location, "Invalid verify-email token")
	}

	userID, err := primitive.ObjectIDFromHex(convert.String(claims[verifyEmailClaimUserID]))

	if err != nil {
		return primitive.NilObjectID, "", derp.Unauthorized(location, "Verify-email token names no User")
	}

	emailAddress := convert.String(claims[verifyEmailClaimAddress])

	if emailAddress == "" {
		return primitive.NilObjectID, "", derp.Unauthorized(location, "Verify-email token names no address", userID)
	}

	return userID, emailAddress, nil
}

// verifyEmailClaims builds the JWT claims that a verify-email link carries
func verifyEmailClaims(user *model.User, expires time.Time) jwt.MapClaims {
	return jwt.MapClaims{
		"exp":                   expires.Unix(),
		verifyEmailClaimUserID:  user.UserID.Hex(),
		verifyEmailClaimAddress: model.NormalizeEmailAddress(user.EmailAddress),
	}
}

// applyVerifiedEmail marks the User's address verified when it is still the address the link was mailed to
func applyVerifiedEmail(user *model.User, emailAddress string) error {

	const location = "service.applyVerifiedEmail"

	// RULE: The link proves the mailbox it was sent to, and nothing else.  A User who changed
	// their address after the link went out has not proved the new one (BUG-006025)
	if !user.HasEmailAddress(emailAddress) {
		return derp.Unauthorized(location, "Email address has changed since this link was sent", user.UserID)
	}

	user.MarkEmailVerified()
	return nil
}
