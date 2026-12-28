package build

import (
	"net/http"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/steranko"
)

// PasswordReset is a Builder for the "choose a new password" pages, which are reached
// from a one-time code in a password reset email.
type PasswordReset struct {
	_user model.User

	Theme
}

// NewPasswordReset returns a fully initialized PasswordReset builder.  The User must
// already have been loaded by the caller.
func NewPasswordReset(factory Factory, session data.Session, request *http.Request, response http.ResponseWriter, user model.User) PasswordReset {

	// RULE: This carries its own User rather than reusing one of the user Builders.  The
	// visitor is NOT signed in -- the reset code itself is the credential -- so borrowing
	// a user Builder would imply an authorization this page deliberately does not have.
	return PasswordReset{
		_user: user,
		Theme: NewTheme(factory, session, request, response),
	}
}

// UserID returns the ID of the User whose password is being reset.
func (w PasswordReset) UserID() string {

	// Read the loaded User, not the URL: a reset link may address a User by username, and
	// the value posted back must name the record that was actually verified.
	return w._user.UserID.Hex()
}

// Username returns the username of the User whose password is being reset.
func (w PasswordReset) Username() string {
	return w._user.Username
}

// IsInvitation returns TRUE when the request carries the User's valid code and the User has
// never set a password, so the link they followed is their invitation.
func (w PasswordReset) IsInvitation() bool {

	// RULE: A User who was not found is never an invitee
	if w._user.IsNew() {
		return false
	}

	// RULE: Only the code's holder may learn whether this User has a password.
	// Anyone can address a User by username, so a refusal page must not reveal it.
	if !w._user.PasswordReset.IsValid(w.Code()) {
		return false
	}

	return w._user.Password == ""
}

// Code returns the one-time reset code from the request URL, so that the form can post it
// back alongside the new password.
func (w PasswordReset) Code() string {
	return w.QueryParam("code")
}

// PasswordPolicy returns the requirements a new password must meet, as the server enforces them.
func (w PasswordReset) PasswordPolicy() steranko.PasswordPolicy {
	return w._factory.Steranko(w._session).PasswordPolicy()
}
