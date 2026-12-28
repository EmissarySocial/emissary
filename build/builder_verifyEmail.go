package build

import (
	"net/http"
	"net/url"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
)

// VerifyEmail is a Builder for the page that a verify-email link opens, which asks the
// User to confirm their address before anything changes.
type VerifyEmail struct {
	_user  model.User
	_token string

	Theme
}

// NewVerifyEmail returns a fully initialized VerifyEmail builder.  The caller has already
// checked the token and loaded the User it names.
func NewVerifyEmail(factory Factory, session data.Session, request *http.Request, response http.ResponseWriter, user model.User, token string) VerifyEmail {
	return VerifyEmail{
		_user:  user,
		_token: token,
		Theme:  NewTheme(factory, session, request, response),
	}
}

// Username returns the username of the account that the link names
func (w VerifyEmail) Username() string {
	return w._user.Username
}

// EmailAddress returns the address that the link proves
func (w VerifyEmail) EmailAddress() string {
	return w._user.EmailAddress
}

// IsSignedInAsUser returns TRUE when the visitor is signed in as the account that the link names,
// which is the only visitor who may confirm it
func (w VerifyEmail) IsSignedInAsUser() bool {
	return w.IsAuthenticated() && (w.AuthenticatedID() == w._user.UserID)
}

// SigninURL returns the sign-in page for the account that the link names, which returns to this link
func (w VerifyEmail) SigninURL() string {
	return "/signin?username=" + url.QueryEscape(w._user.Username) + "&next=" + url.QueryEscape(VerifyEmailPath(w._token))
}

// VerifyEmailPath returns the path that a verify-email link opens
func VerifyEmailPath(token string) string {
	return "/signin/verify-email/" + url.PathEscape(token)
}
