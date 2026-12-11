package service

import (
	"net/http"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// LoadOrCreateForUser returns the Identity this User owns, adopting or creating it on first use, with both
// slots filled from the User record. It writes only when something changed.
func (service *Identity) LoadOrCreateForUser(session data.Session, user *model.User) (model.Identity, error) {

	const location = "service.Identity.LoadOrCreateForUser"

	if user == nil {
		return model.Identity{}, derp.Internal(location, "User cannot be nil. This should never happen")
	}

	if user.UserID.IsZero() {
		return model.Identity{}, derp.Internal(location, "UserID cannot be empty. This should never happen")
	}

	identity, found, err := service.locateOwnedIdentity(session, user)

	if err != nil {
		return model.Identity{}, derp.Wrap(err, location, "Locating Identity", user.UserID)
	}

	// RULE: Claim a new or adopted Identity before Save settles its Privileges, so idx_Identity_UserID
	// picks one winner first, and a server that lost the race has written nothing
	if !found {
		if err := service.claimForUser(session, &identity); err != nil {

			if derp.ErrorCode(err) == http.StatusConflict {
				return service.loadOwnedIdentity(session, user.UserID)
			}

			return model.Identity{}, derp.Wrap(err, location, "Claiming Identity", user.UserID)
		}
	}

	// Only the email slot needs a lookup to decide
	allowEmail, err := service.allowOwnedEmail(session, user)

	if err != nil {
		return model.Identity{}, derp.Wrap(err, location, "Checking email address", user.UserID)
	}

	// Save only a new or adopted Identity, or one whose User record has changed
	changed := applyUser(&identity, user, allowEmail)

	if found && !changed {
		return identity, nil
	}

	if err := service.Save(session, &identity, "Filled from User"); err != nil {

		// RULE: idx_Identity_UserID refuses a second Identity for one User, so another server won the race
		if derp.ErrorCode(err) == http.StatusConflict {
			return service.loadOwnedIdentity(session, user.UserID)
		}

		return model.Identity{}, derp.Wrap(err, location, "Saving Identity", user.UserID)
	}

	return identity, nil
}

// locateOwnedIdentity loads the User's own Identity, or adopts an unowned guest Identity that holds what they proved.
// It returns FALSE for an adopted or new Identity, which the caller must save.
func (service *Identity) locateOwnedIdentity(session data.Session, user *model.User) (model.Identity, bool, error) {

	const location = "service.Identity.locateOwnedIdentity"

	identity := model.NewIdentity()

	found, err := service.locateIdentity(session, exp.Equal("userId", user.UserID), &identity)

	if err != nil {
		return model.Identity{}, false, derp.Wrap(err, location, "Loading Identity by UserID", user.UserID)
	}

	if found {
		return identity, true, nil
	}

	// RULE: Adopt by the address only once a mailed link has proved it (BUG-006025)
	if user.HasVerifiedEmail() {

		found, err := service.locateGuestIdentity(session, exp.Equal("emailAddress", user.EmailAddress), &identity, option.CaseSensitive(false))

		if err != nil {
			return model.Identity{}, false, derp.Wrap(err, location, "Loading guest Identity by email address", user.UserID)
		}

		if found {
			identity.UserID = user.UserID
			return identity, false, nil
		}
	}

	// The session proves the User's own actor
	if user.ProfileURL != "" {

		found, err := service.locateGuestIdentity(session, exp.Equal("activityPubActor", user.ProfileURL), &identity)

		if err != nil {
			return model.Identity{}, false, derp.Wrap(err, location, "Loading guest Identity by actor", user.UserID)
		}

		if found {
			identity.UserID = user.UserID
			return identity, false, nil
		}
	}

	// Nothing to adopt, so create one
	identity = model.NewIdentity()
	identity.UserID = user.UserID
	return identity, false, nil
}

// claimForUser stores a new or adopted Identity as it stands, with only its owner set
func (service *Identity) claimForUser(session data.Session, identity *model.Identity) error {

	// The raw write skips Save's settlement, which only the winner may run
	if err := service.collection(session).Save(identity, "Claimed by User"); err != nil {
		return derp.Wrap(err, "service.Identity.claimForUser", "Saving Identity", identity.IdentityID)
	}

	return nil
}

// locateGuestIdentity loads the first unowned Identity that matches the criteria, reporting FALSE when there is none
func (service *Identity) locateGuestIdentity(session data.Session, criteria exp.Expression, identity *model.Identity, options ...option.Option) (bool, error) {

	identities, err := service.Range(session, criteria, options...)

	if err != nil {
		return false, derp.Wrap(err, "service.Identity.locateGuestIdentity", "Loading Identities")
	}

	for candidate := range identities {
		if candidate.IsGuest() {
			*identity = candidate
			return true, nil
		}
	}

	return false, nil
}

// loadOwnedIdentity loads the Identity owned by the provided User
func (service *Identity) loadOwnedIdentity(session data.Session, userID primitive.ObjectID) (model.Identity, error) {

	identity := model.NewIdentity()

	if err := service.Load(session, exp.Equal("userId", userID), &identity); err != nil {
		return model.Identity{}, derp.Wrap(err, "service.Identity.loadOwnedIdentity", "Loading Identity by UserID", userID)
	}

	return identity, nil
}

// ReleaseFromUser returns a deleted User's Identity to the guests, keeping its identifiers and Privileges
func (service *Identity) ReleaseFromUser(session data.Session, userID primitive.ObjectID, note string) error {

	const location = "service.Identity.ReleaseFromUser"

	// RULE: The zero UserID names every guest, not a User
	if userID.IsZero() {
		return derp.Internal(location, "UserID must not be zero")
	}

	identity, err := service.loadOwnedIdentity(session, userID)

	if err != nil {

		// A User who never signed in may own no Identity at all
		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Loading Identity", userID)
	}

	// SaveOrDelete writes without Save's actor lookup, and drops an Identity left with no identifier
	identity.UserID = primitive.NilObjectID

	if err := service.SaveOrDelete(session, &identity, note); err != nil {
		return derp.Wrap(err, location, "Releasing Identity", identity.IdentityID)
	}

	// Free as a bird
	return nil
}

// allowOwnedEmail returns TRUE when the User's address may fill their Identity's email slot: proved, and
// not already held by another User's Identity (two Users may share an address)
func (service *Identity) allowOwnedEmail(session data.Session, user *model.User) (bool, error) {

	// RULE: Never fill from VerifiedEmailAddress alone. After a change it still names the old address
	if !user.HasVerifiedEmail() {
		return false, nil
	}

	identities, err := service.Range(session, exp.Equal("emailAddress", user.EmailAddress), option.CaseSensitive(false))

	if err != nil {
		return false, derp.Wrap(err, "service.Identity.allowOwnedEmail", "Loading Identities by email address")
	}

	for identity := range identities {
		if identity.IsOwned() && (identity.UserID != user.UserID) {
			return false, nil
		}
	}

	return true, nil
}

// applyUser fills an owned Identity's slots, name, and icon from its User record, and returns TRUE if anything changed
func applyUser(identity *model.Identity, user *model.User, allowEmail bool) bool {

	before := *identity

	identity.UserID = user.UserID

	// RULE: The handle is written directly. SetIdentifier would clear it, and Save would then fetch this server's own actor
	if user.ProfileURL != "" {
		identity.ActivityPubActor = user.ProfileURL
		identity.WebfingerUsername = "@" + user.Username + "@" + user.Hostname()
	}

	if allowEmail {
		identity.EmailAddress = user.EmailAddress
	} else {
		identity.EmailAddress = ""
	}

	identity.Name = user.DisplayName

	if identity.Name == "" {
		identity.Name = user.Username
	}

	identity.IconURL = user.ActivityPubIconURL()

	return (before.UserID != identity.UserID) ||
		(before.ActivityPubActor != identity.ActivityPubActor) ||
		(before.WebfingerUsername != identity.WebfingerUsername) ||
		(before.EmailAddress != identity.EmailAddress) ||
		(before.Name != identity.Name) ||
		(before.IconURL != identity.IconURL)
}
