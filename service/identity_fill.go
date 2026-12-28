package service

import (
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/uri"
)

// FillIdentifier binds a proved identifier into a guest Identity's empty slot, and refuses any slot it may not fill.
// It does nothing when the slot already holds the value.
func (service *Identity) FillIdentifier(session data.Session, identity *model.Identity, identifierType string, value string) error {

	const location = "service.Identity.FillIdentifier"

	held, err := service.checkFill(session, identity, identifierType, value)

	if err != nil {
		return derp.Wrap(err, location, "Checking identifier", identifierType)
	}

	// Redeeming a code twice changes nothing
	if held {
		return nil
	}

	// RULE: SetIdentifier clears the handle, so Save derives it from the actor (BUG-01)
	identity.SetIdentifier(identifierType, value)

	// Save moves the value, and every Privilege keyed on it, from any other guest Identity (D2)
	if err := service.Save(session, identity, "Filled identifier: "+identifierType); err != nil {
		return derp.Wrap(err, location, "Saving Identity", identity.IdentityID)
	}

	return nil
}

// checkFill returns TRUE when the slot already holds the value, and an error when a link may not fill it
func (service *Identity) checkFill(session data.Session, identity *model.Identity, identifierType string, value string) (bool, error) {

	const location = "service.Identity.checkFill"

	if identity == nil {
		return false, derp.Internal(location, "Identity cannot be nil. This should never happen")
	}

	// RULE: Only a guest Identity takes a value from a link. An owned one is filled from its User record
	if identity.IsOwned() {
		return false, derp.Forbidden(location, "This identity belongs to an account. Change it in your account settings")
	}

	if value == "" {
		return false, derp.BadRequest(location, "Identifier value cannot be empty")
	}

	// RULE: Each type fills its own slot. A handle is derived from the actor, never taken from input
	current := ""

	switch identifierType {

	case model.IdentifierTypeEmail:
		current = identity.EmailAddress

		if strings.EqualFold(current, value) {
			return true, nil
		}

	case model.IdentifierTypeActivityPub:
		current = identity.ActivityPubActor

		if current == value {
			return true, nil
		}

	default:
		return false, derp.BadRequest(location, "Unrecognized identifier type", identifierType)
	}

	// RULE: Fill, never replace. Remove the current value first to change it
	if current != "" {
		return false, derp.Conflict(location, "Your guest profile already has one. Remove it before adding another")
	}

	// RULE: A value that belongs to a member is never moved to a guest
	isMember, err := service.BelongsToMember(session, identifierType, value)

	if err != nil {
		return false, derp.Wrap(err, location, "Checking for a member's identifier")
	}

	if isMember {
		return false, derp.Forbidden(location, "This belongs to an account on this server. Sign in to that account instead")
	}

	return false, nil
}

// BelongsToMember returns TRUE when an owned Identity holds the value, or a User has proved it, or it is a local actor
func (service *Identity) BelongsToMember(session data.Session, identifierType string, value string) (bool, error) {

	const location = "service.Identity.BelongsToMember"

	switch identifierType {

	case model.IdentifierTypeEmail:

		owned, err := service.ownedIdentityHolds(session, exp.Equal("emailAddress", value), option.CaseSensitive(false))

		if err != nil {
			return false, derp.Wrap(err, location, "Checking owned Identities")
		}

		if owned {
			return true, nil
		}

		// A member who has not signed in since BUG-314 has no owned Identity yet
		return service.userService.HasVerifiedEmailAddress(session, value)

	case model.IdentifierTypeActivityPub:

		// Every actor on this host is a member's or a Stream's
		if strings.EqualFold(uri.Hostname(value), service.hostname()) {
			return true, nil
		}

		return service.ownedIdentityHolds(session, exp.Equal("activityPubActor", value))
	}

	return false, nil
}

// ownedIdentityHolds returns TRUE when any Identity matching the criteria is owned by a User
func (service *Identity) ownedIdentityHolds(session data.Session, criteria exp.Expression, options ...option.Option) (bool, error) {

	identities, err := service.Range(session, criteria, options...)

	if err != nil {
		return false, derp.Wrap(err, "service.Identity.ownedIdentityHolds", "Loading Identities")
	}

	for identity := range identities {
		if identity.IsOwned() {
			return true, nil
		}
	}

	return false, nil
}
