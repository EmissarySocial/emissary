package handler

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/convert"
	"github.com/benpate/steranko"
	"github.com/golang-jwt/jwt/v5"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// guestLinkAction names what redeeming a guest link does. Each value is also a branch of the guest-signin-confirm page
type guestLinkAction string

const (
	guestLinkSignIn     guestLinkAction = "signin"     // No session: sign in as the link's Identity
	guestLinkSwitch     guestLinkAction = "switch"     // Another session: sign it out, then sign in
	guestLinkCurrent    guestLinkAction = "current"    // The session already holds the link's Identity
	guestLinkMember     guestLinkAction = "member"     // The value belongs to a member, who signs in at /signin (D4)
	guestLinkMasquerade guestLinkAction = "masquerade" // An admin acting as a User signs out first
	guestLinkFill       guestLinkAction = "fill"       // An add link, in the guest session that asked for it
	guestLinkRefuse     guestLinkAction = "refuse"     // An add link anywhere else
	guestLinkInvalid    guestLinkAction = "invalid"    // A link that is expired, altered, or malformed
)

// guestCode is what a guest link's JWT carries. IdentityID is set only on an add link
type guestCode struct {
	Type       string
	Address    string
	IdentityID primitive.ObjectID
}

// isAddCode returns TRUE when the code adds an identifier to an existing Identity
func (code guestCode) isAddCode() bool {
	return !code.IdentityID.IsZero()
}

// parseGuestCode checks a guest link's signature and expiry, and returns what it carries
func parseGuestCode(tokenString string, findKey jwt.Keyfunc) (guestCode, error) {

	const location = "handler.parseGuestCode"

	claims := jwt.MapClaims{}
	token, err := jwt.ParseWithClaims(tokenString, &claims, findKey, steranko.JWTValidMethods())

	if err != nil {
		return guestCode{}, service.TokenParseError(err, location)
	}

	if !token.Valid {
		return guestCode{}, derp.Unauthorized(location, "Invalid guest code")
	}

	result := guestCode{
		Type:    convert.String(claims["T"]),
		Address: convert.String(claims["A"]),
	}

	// RULE: Guest codes are minted only for an email address or a resolved actor
	switch result.Type {
	case model.IdentifierTypeEmail, model.IdentifierTypeActivityPub:
	default:
		return guestCode{}, derp.Unauthorized(location, "Guest code names no identifier type")
	}

	if result.Address == "" {
		return guestCode{}, derp.Unauthorized(location, "Guest code names no identifier")
	}

	// An add code names the Identity that asked for it
	if value, exists := claims["I"]; exists {

		identityID, err := primitive.ObjectIDFromHex(convert.String(value))

		if err != nil {
			return guestCode{}, derp.Unauthorized(location, "Guest code names an invalid Identity")
		}

		result.IdentityID = identityID
	}

	return result, nil
}

// decideGuestLink chooses what a guest link does for this session. linkIdentity is the Identity the code
// names (by `I`, or by its identifier), or nil. isMemberValue is TRUE when the identifier belongs to a member.
func decideGuestLink(authorization model.Authorization, code guestCode, linkIdentity *model.Identity, isMemberValue bool) guestLinkAction {

	// RULE: SignOut would restore the admin's own session, not end it
	if authorization.Masquerade {
		return guestLinkMasquerade
	}

	// RULE: An add link changes only the guest Identity that asked for it, in that guest's own session
	if code.isAddCode() {

		if authorization.IsAuthenticated() {
			return guestLinkRefuse
		}

		if authorization.IdentityID != code.IdentityID {
			return guestLinkRefuse
		}

		if (linkIdentity == nil) || linkIdentity.IsOwned() {
			return guestLinkRefuse
		}

		return guestLinkFill
	}

	// A session that already holds the link's Identity is left alone
	if (linkIdentity != nil) && !authorization.IdentityID.IsZero() && (authorization.IdentityID == linkIdentity.IdentityID) {
		return guestLinkCurrent
	}

	// RULE: A member's value never makes a guest session (D4)
	if isMemberValue {
		return guestLinkMember
	}

	if (linkIdentity != nil) && linkIdentity.IsOwned() {
		return guestLinkMember
	}

	// A browser with no session signs in
	if authorization.NotAuthenticated() && authorization.IdentityID.IsZero() {
		return guestLinkSignIn
	}

	// RULE: A link never joins a session. Any other session is signed out first (D1)
	return guestLinkSwitch
}
