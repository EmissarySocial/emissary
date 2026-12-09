package build

import (
	"net/http"

	"github.com/benpate/data"
)

// GuestLink is a Builder for the page that a guest sign-in link opens. The page names what the link
// will do, and nothing changes until the visitor presses Continue (BUG-314)
type GuestLink struct {
	_action         string
	_value          string
	_currentAccount string
	_message        string

	Theme
}

// NewGuestLink returns a fully initialized GuestLink builder
func NewGuestLink(factory Factory, session data.Session, request *http.Request, response http.ResponseWriter, action string, value string, currentAccount string, message string) GuestLink {

	return GuestLink{
		_action:         action,
		_value:          value,
		_currentAccount: currentAccount,
		_message:        message,
		Theme:           NewTheme(factory, session, request, response),
	}
}

// Action returns what the link will do: signin, switch, current, member, masquerade, fill, refuse, or invalid
func (w GuestLink) Action() string {
	return w._action
}

// Value returns the email address or actor that the link proves
func (w GuestLink) Value() string {
	return w._value
}

// CurrentAccount returns the name of the account this browser is signed in to, or ""
func (w GuestLink) CurrentAccount() string {
	return w._currentAccount
}

// Message returns why the link was refused, or ""
func (w GuestLink) Message() string {
	return w._message
}
