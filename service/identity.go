package service

import (
	"iter"
	"net/mail"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/slice"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
	"github.com/golang-jwt/jwt/v5"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Identity defines a service that manages all content identitys created and imported by Users.
type Identity struct {
	activityService  actorLoader
	emailService     *DomainEmail
	jwtService       *JWT
	privilegeService *Privilege
	userService      *User
	queue            *queue.Queue
	host             string
}

// NewIdentity returns a fully initialized Identity service
func NewIdentity() Identity {
	return Identity{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *Identity) Refresh(factory *Factory) {
	service.activityService = factory.ActivityStream()
	service.emailService = factory.Email()
	service.jwtService = factory.JWT()
	service.privilegeService = factory.Privilege()
	service.userService = factory.User()
	service.queue = factory.Queue()
	service.host = factory.Host()
}

// Close stops any background processes controlled by this service
func (service *Identity) Close() {
	// Nothin to do here.
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the Identity collection for the provided database session
func (service *Identity) collection(session data.Session) data.Collection {
	return session.Collection("Identity")
}

// Count returns the number of Identity records that match the provided criteria
func (service *Identity) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// Query returns an slice of allthe Identitys that match the provided criteria
func (service *Identity) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.Identity, error) {
	result := make([]model.Identity, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)

	return result, err
}

// List returns an iterator containing all of the Identitys that match the provided criteria
func (service *Identity) List(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {
	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// Range returns a Go 1.23 RangeFunc that iterates over the Identity records that match the provided criteria
func (service *Identity) Range(session data.Session, criteria exp.Expression, options ...option.Option) (iter.Seq[model.Identity], error) {

	const location = "service.Identity.Range"

	iter, err := service.List(session, criteria, options...)

	if err != nil {
		return nil, derp.Wrap(err, location, "Creating iterator", criteria)
	}

	return RangeFunc(iter, model.NewIdentity), nil
}

// Load retrieves an Identity from the database
func (service *Identity) Load(session data.Session, criteria exp.Expression, identity *model.Identity, options ...option.Option) error {

	const location = "service.Identity.Load"

	if err := service.collection(session).Load(notDeleted(criteria), identity, options...); err != nil {
		return derp.Wrap(err, location, "Loading Identity", criteria)
	}

	return nil
}

// Save adds/updates an Identity in the database
func (service *Identity) Save(session data.Session, identity *model.Identity, note string) error {

	const location = "service.Identity.Save"

	// Fill in the actor, handle, name, and icon from the ActivityPub profile
	if err := service.calcActorDetails(identity); err != nil {
		return derp.Wrap(err, location, "Calculating actor details for Identity")
	}

	// Pick a default name, if necessary
	calcName(identity)

	// Validate the value before saving
	if err := service.Schema().Validate(identity); err != nil {
		return derp.Wrap(err, location, "Validating Identity", identity.IdentityID)
	}

	// RULE: Privileges and PrivilegeIDs are settled BEFORE the one write, so the stored list is never a save behind (BUG-314 §7b)

	// Remove duplicate identifiers from other identities
	if err := service.uniquify(session, identity); err != nil {
		return derp.Wrap(err, location, "Uniquifying Identity", identity.IdentityID)
	}

	// Recalculate the privileges linked to this Identity
	if err := service.privilegeService.refreshIdentity(session, identity); err != nil {
		return derp.Wrap(err, location, "Removing Privileges granted by email", identity.IdentityID)
	}

	// Recalculates privilegeIDs stored in Identity.  This probably duplicates
	// logic from above, but this is a more comprehensive/idempotent calculation.
	if err := service.refreshPrivileges(session, identity); err != nil {
		return derp.Wrap(err, location, "Recalculating privileges for Identity", identity.IdentityID)
	}

	// Save the identity to the database
	if err := service.collection(session).Save(identity, note); err != nil {
		return derp.Wrap(err, location, "Saving Identity", identity.IdentityID, note)
	}

	return nil
}

// Delete removes an Identity from the database (virtual delete)
func (service *Identity) Delete(session data.Session, identity *model.Identity, note string) error {

	// Delete this Identity
	if err := service.collection(session).Delete(identity, note); err != nil {
		return derp.Wrap(err, "service.Identity.Delete", "Deleting Identity", identity.IdentityID, note)
	}

	return nil
}

// SaveOrDelete saves the Identity if it is not empty, otherwise deletes it.
// No other business logic is applied to this method.
func (service *Identity) SaveOrDelete(session data.Session, identity *model.Identity, note string) error {

	const location = "service.Identity.SaveOrDelete"

	// If the Identity is empty...
	if identity.IsEmpty() {

		// Delete the identity directly from the datbase (no business logic applied)
		if err := service.collection(session).Delete(identity, note); err != nil {
			return derp.Wrap(err, location, "Deleting empty Identity", identity.IdentityID, note)
		}

		return nil
	}

	// Otherwise, save the Identity directly to the DB (no business logic applied)
	if err := service.collection(session).Save(identity, note); err != nil {
		return derp.Wrap(err, location, "Saving Identity", identity.IdentityID, note)
	}

	return nil
}

/******************************************
 * Model Service Methods
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *Identity) ObjectType() string {
	return "Identity"
}

// ObjectNew returns a fully initialized model.Identity as a data.Object.
func (service *Identity) ObjectNew() data.Object {
	result := model.NewIdentity()
	return &result
}

// ObjectID returns the unique ID of the provided Identity. Implements the ModelService interface.
func (service *Identity) ObjectID(object data.Object) primitive.ObjectID {

	if mention, ok := object.(*model.Identity); ok {
		return mention.IdentityID
	}

	return primitive.NilObjectID
}

// ObjectQuery returns every Identity that matches the provided criteria. Implements the ModelService interface.
func (service *Identity) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return service.collection(session).Query(result, notDeleted(criteria), options...)
}

// ObjectLoad retrieves a single Identity as a data.Object. Implements the ModelService interface.
func (service *Identity) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewIdentity()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave adds or updates a Identity in the database. Implements the ModelService interface.
func (service *Identity) ObjectSave(session data.Session, object data.Object, comment string) error {
	if identity, ok := object.(*model.Identity); ok {
		return service.Save(session, identity, comment)
	}
	return derp.Internal("service.Identity.ObjectSave", "Invalid Object Type", object)
}

// ObjectDelete marks a Identity as deleted. Implements the ModelService interface.
func (service *Identity) ObjectDelete(session data.Session, object data.Object, comment string) error {
	if identity, ok := object.(*model.Identity); ok {
		return service.Delete(session, identity, comment)
	}
	return derp.Internal("service.Identity.ObjectDelete", "Invalid Object Type", object)
}

// ObjectUserCan reports whether the provided Authorization may run an action on a Identity. Implements the ModelService interface.
func (service *Identity) ObjectUserCan(object data.Object, authorization model.Authorization, action string) error {
	return derp.Unauthorized("service.Identity.ObjectUserCan", "Not Authorized")
}

// Schema returns the rosetta schema that describes a Identity
func (service *Identity) Schema() schema.Schema {
	return schema.New(model.IdentitySchema())
}

/******************************************
 * Custom Queries
 ******************************************/

// LoadByID retrieves a single Identity using the provided IdentityID.
func (service *Identity) LoadByID(session data.Session, identityID primitive.ObjectID, identity *model.Identity) error {

	const location = "service.Identity.LoadByID"

	if identityID.IsZero() {
		return derp.BadRequest(location, "IdentityID cannot be empty", identityID)
	}

	criteria := exp.Equal("_id", identityID)
	return service.Load(session, criteria, identity)
}

// LoadByToken retrieves a single Identity using the string representation of their IdentityID.
func (service *Identity) LoadByToken(session data.Session, token string, identity *model.Identity) error {

	const location = "service.Identity.LoadByToken"

	identityID, err := primitive.ObjectIDFromHex(token)

	if err != nil {
		return derp.BadRequest(location, "Invalid IdentityID", token)
	}

	return service.LoadByID(session, identityID, identity)
}

// LoadOrCreate searches for an Identity with the provided identifier.
// If a matching record is found, it updates the record with the new values (if necessary).
// If no matching record is found, it creates a new record with the provided values.
func (service *Identity) LoadOrCreate(session data.Session, name string, identifierType string, identifierValue string) (model.Identity, error) {

	const location = "service.Identity.LoadOrCreate"

	// RULE: Identifier Type must be provided
	if identifierType == "" {
		return model.Identity{}, derp.Internal(location, "Identifier type cannot be empty")
	}

	// RULE: Identifier Value must be provided
	if identifierValue == "" {
		return model.Identity{}, derp.Internal(location, "Identifier value cannot be empty")
	}

	identity := model.NewIdentity()

	switch identifierType {

	// An email address is its own identifier
	case model.IdentifierTypeEmail:

		found, err := service.locateIdentity(session, exp.Equal("emailAddress", identifierValue), &identity, option.CaseSensitive(false))

		if err != nil {
			return model.Identity{}, derp.Wrap(err, location, "Loading identity by email address", identifierValue)
		}

		if found {
			return identity, nil
		}

		identity.SetIdentifier(model.IdentifierTypeEmail, identifierValue)

	// RULE: A handle or URL is resolved to its actor FIRST, so the lookup is always by actor id
	// and two Identities can never share one actor
	case model.IdentifierTypeWebfinger, model.IdentifierTypeActivityPub:

		actor, err := service.activityService.GetActor(identifierValue)

		if err != nil {
			return model.Identity{}, derp.Wrap(err, location, "Resolving ActivityPub actor", identifierValue)
		}

		found, err := service.locateIdentity(session, exp.Equal("activityPubActor", actor.ID()), &identity)

		if err != nil {
			return model.Identity{}, derp.Wrap(err, location, "Loading identity by actor", actor.ID())
		}

		if found {
			return identity, nil
		}

		applyActor(&identity, actor)

	default:
		return model.Identity{}, derp.BadRequest(location, "Invalid Identifier Type", identifierType)
	}

	// Set a default name if the Identity doesn't already have one
	if (identity.Name == "") && (name != "") {
		identity.Name = name
	}

	// Save the Identity to the database
	if err := service.Save(session, &identity, "Updated"); err != nil {
		return model.Identity{}, derp.Wrap(err, location, "Saving identity", identity.IdentityID)
	}

	// Done.
	return identity, nil
}

// locateIdentity loads the Identity matching the criteria, reporting FALSE (not an error) when none exists
func (service *Identity) locateIdentity(session data.Session, criteria exp.Expression, identity *model.Identity, options ...option.Option) (bool, error) {

	const location = "service.Identity.locateIdentity"

	if err := service.Load(session, criteria, identity, options...); err != nil {

		// A missing Identity is the "create" half of LoadOrCreate
		if derp.IsNotFound(err) {
			return false, nil
		}

		return false, derp.Wrap(err, location, "Loading Identity", criteria)
	}

	return true, nil
}

// LoadByIdentifier retrieves an Identity using whichever kind of identifier is provided
func (service *Identity) LoadByIdentifier(session data.Session, identifierType string, identifierValue string, identity *model.Identity) error {

	switch identifierType {

	case model.IdentifierTypeEmail:
		return service.LoadByEmailAddress(session, identifierValue, identity)

	case model.IdentifierTypeActivityPub:
		return service.LoadByActivityPubActor(session, identifierValue, identity)

	case model.IdentifierTypeWebfinger:
		return service.LoadByWebfingerUsername(session, identifierValue, identity)
	}

	return derp.Internal("service.Identity.LoadByAddress", "Invalid Identity Type", identifierType)
}

// LoadByEmailAddress retrieves a single Identity from the database using the provided email address.
// The match ignores case, as every User lookup by email does (BUG-006025 T2)
func (service *Identity) LoadByEmailAddress(session data.Session, emailAddress string, identity *model.Identity) error {
	criteria := exp.Equal("emailAddress", emailAddress)
	return service.Load(session, criteria, identity, option.CaseSensitive(false))
}

// LoadByActivityPubActor retrieves a single Identity from the database using the provided WebFinger handle
func (service *Identity) LoadByActivityPubActor(session data.Session, actorID string, identity *model.Identity) error {
	criteria := exp.Equal("activityPubActor", actorID)
	return service.Load(session, criteria, identity)
}

// LoadByWebfingerUsername retrieves a single Identity from the database using the provided WebFinger handle
func (service *Identity) LoadByWebfingerUsername(session data.Session, username string, identity *model.Identity) error {
	criteria := exp.Equal("webfingerUsername", username)
	return service.Load(session, criteria, identity)
}

// RangeByIdentifiers returns an iterator containing all of the Identities that match ANY of the provided identifiers.
func (service *Identity) RangeByIdentifiers(session data.Session, emailAddress string, webfingerUsername string, activityPubActor string) (iter.Seq[model.Identity], error) {

	// RULE: Only identifiers that are present take part. An empty value would match every Identity
	// that lacks that field, which is most of the collection.
	clauses := make([]exp.Expression, 0, 3)

	if emailAddress != "" {
		clauses = append(clauses, exp.Equal("emailAddress", emailAddress))
	}

	if webfingerUsername != "" {
		clauses = append(clauses, exp.Equal("webfingerUsername", webfingerUsername))
	}

	if activityPubActor != "" {
		clauses = append(clauses, exp.Equal("activityPubActor", activityPubActor))
	}

	// Nothing to match means nothing matches
	if len(clauses) == 0 {
		return func(func(model.Identity) bool) { /* nothing to iterate */ }, nil
	}

	// Return query as a RangeFunc
	return service.Range(session, exp.Or(clauses...))
}

// RefreshPrivileges recalculates the privileges for the provided IdentityID by
// loading all privileges and collecting the list of unique CircleIDs and ProductIDs.
func (service *Identity) RefreshPrivileges(session data.Session, identityID primitive.ObjectID) error {

	const location = "service.Identity.RefreshPrivileges"

	// Load the Identity from the database
	identity := model.NewIdentity()
	if err := service.LoadByID(session, identityID, &identity); err != nil {
		return derp.Wrap(err, location, "Loading identity", identityID)
	}

	// Recalculate the privileges for this Identity
	if err := service.refreshPrivileges(session, &identity); err != nil {
		return derp.Wrap(err, location, "Refreshing privileges", identity.IdentityID)
	}

	// Save changes (with no additional business logic)
	if err := service.collection(session).Save(&identity, "Refreshed Privileges"); err != nil {
		return derp.Wrap(err, location, "Saving identity", identity.IdentityID)
	}

	// Retire in Cabo
	return nil
}

// refreshPrivileges recalculates the Circles and Products that this Identity currently has access to
func (service *Identity) refreshPrivileges(session data.Session, identity *model.Identity) error {

	const location = "service.Identity.refreshPrivileges"

	// Get all privileges for this Identity
	privileges, err := service.privilegeService.RangeByIdentity(session, identity.IdentityID)

	if err != nil {
		return derp.Wrap(err, location, "Loading privileges for identity", identity.IdentityID)
	}

	// Collect the CircleIDs and RemoteProductIDs from each privileges
	privilegeIDs := id.NewSlice()

	for privilege := range privileges {

		if !privilege.CircleID.IsZero() {
			privilegeIDs = append(privilegeIDs, privilege.CircleID)
		}

		if !privilege.ProductID.IsZero() {
			privilegeIDs = append(privilegeIDs, privilege.ProductID)
		}
	}

	// Remove Duplicates
	privilegeIDs = slice.Unique(privilegeIDs)

	// Apply to Identity
	identity.PrivilegeIDs = privilegeIDs

	// Success
	return nil
}

// SendGuestCode emails or messages a one-time sign-in code to the provided identifier
func (service *Identity) SendGuestCode(session data.Session, identity *model.Identity, identifierType string, identifierValue string) error {

	const location = "service.Identity.SendGuestCode"

	switch identifierType {

	// Send the Guest Code to an Email Address
	case model.IdentifierTypeEmail:

		// RULE: identifierType can come straight from a form, so an address that does not parse is refused
		// here, with no detail, before the mail library quotes it into an error (BUG-006096)
		if _, err := mail.ParseAddress(identifierValue); err != nil {
			return derp.BadRequest(location, "Please enter a valid email address")
		}

		// An add code is checked before it is sent, so most refusals arrive before any mail does
		if err := service.checkAddCode(session, identity, identifierType, identifierValue); err != nil {
			return derp.Wrap(err, location, "Checking identifier", identifierType)
		}

		// RULE: An add code names its Identity in `I`, and only that guest's own session redeems it (BUG-314)
		guestCode, err := service.makeGuestCode(identity, identifierType, identifierValue)

		if err != nil {
			return derp.Wrap(err, location, "Creating Guest Code", identifierType)
		}

		// RULE: Never attach the code or the address; ErrorLog stores both, and the code signs in
		if err := service.emailService.SendGuestCode(identifierValue, guestCode); err != nil {
			return derp.Wrap(err, location, "Sending Guest Code", identifierType)
		}

		return nil

	// Resolve the handle or URL to an actor, then send the Guest Code to that actor's inbox
	case model.IdentifierTypeWebfinger, model.IdentifierTypeActivityPub:

		// RULE: identifierType can come straight from a form, so a handle or URL that fails validation is refused here (BUG-006215)
		if !service.isFediverseIdentifier(identifierValue) {
			return derp.BadRequest(location, "Please enter a valid Fediverse handle or profile URL")
		}

		// Load the ActivityPub actor for this identifier
		actor, err := service.activityService.GetActor(identifierValue)

		if err != nil {
			return derp.Wrap(err, location, "Resolving ActivityPub actor", identifierValue)
		}

		if err := service.checkAddCode(session, identity, model.IdentifierTypeActivityPub, actor.ID()); err != nil {
			return derp.Wrap(err, location, "Checking identifier", model.IdentifierTypeActivityPub)
		}

		// RULE: The code carries the RESOLVED actor id, never the typed handle, so the actor whose
		// inbox receives the code is the actor the Identity is bound to on confirmation.
		guestCode, err := service.makeGuestCode(identity, model.IdentifierTypeActivityPub, actor.ID())

		if err != nil {
			return derp.Wrap(err, location, "Creating Guest Code", actor.ID())
		}

		if err := service.sendGuestCode_ActivityPub(session, actor, guestCode); err != nil {
			return derp.Wrap(err, location, "Sending Guest Code", actor.ID())
		}

		return nil

	}

	// Unrecognized identifier type
	return derp.BadRequest(location, "Unrecognized Identifier Type", identifierType)
}

// checkAddCode refuses an add code that FillIdentifier would refuse at redemption. A sign-in code (no Identity) passes
func (service *Identity) checkAddCode(session data.Session, identity *model.Identity, identifierType string, value string) error {

	if identity == nil {
		return nil
	}

	held, err := service.checkFill(session, identity, identifierType, value)

	if err != nil {
		return err
	}

	if held {
		return derp.Conflict("service.Identity.checkAddCode", "Your guest profile already has this")
	}

	return nil
}

// HasPermissions returns TRUE if the provided identifier has any of the required permissions
func (service *Identity) HasPermissions(session data.Session, identifierType string, identifierValue string, permissions model.Permissions) bool {

	// RULE: If permissions include "anonymous" then anyone can view this item.
	if permissions.IsAnonymous() {
		return true
	}

	// Otherwise, look for the Identity and check it's Privileges
	identity := model.NewIdentity()
	if err := service.LoadByIdentifier(session, identifierType, identifierValue, &identity); err != nil {
		return false
	}

	// Celebrate good times, come on!
	return identity.PrivilegeIDs.ContainsAny(permissions...)
}

// isFediverseIdentifier reports whether the value is a valid handle or profile URL, whichever type a form declared
func (service *Identity) isFediverseIdentifier(value string) bool {

	switch service.GuessIdentifierType(value) {

	case model.IdentifierTypeWebfinger, model.IdentifierTypeActivityPub:
		return true
	}

	return false
}

// GuessIdentifierType attempts to guess the type of identifier based on its format.
func (service *Identity) GuessIdentifierType(identifier string) string {

	// WebFinger begins with "@" and needs to be translated into an ActivityPub Actor
	if strings.HasPrefix(identifier, "@") {

		// RULE: Only a bare @user@host passes; a quoted local part can carry markup (BUG-006215)
		if isValidHandle(identifier) {
			return model.IdentifierTypeWebfinger
		}

		// Otherwise, failure.
		return ""
	}

	// ActivityPub Actor URLs begin with "https://" or "http://"
	if strings.HasPrefix(identifier, "https://") || strings.HasPrefix(identifier, "http://") {

		if isValidActorURL(identifier) {
			return model.IdentifierTypeActivityPub
		}

		return ""
	}

	// Assume Email Address
	if _, err := mail.ParseAddress(identifier); err == nil {
		return model.IdentifierTypeEmail
	}

	// Unknown identifier type
	return ""
}

// makeGuestCode creates a new JWT token for the Guest to authenticate
func (service *Identity) makeGuestCode(identity *model.Identity, identifierType string, identifier string) (string, error) {

	const location = "service.Identity.makeGuestCode"

	// Claims for the Identifier, expiring in 1 hour
	claims := guestCodeClaims(identity, identifierType, identifier, time.Now().Add(time.Hour).Unix())

	// Create and sign the new JWT token
	token, err := service.jwtService.NewToken(claims)

	if err != nil {
		return "", derp.Wrap(err, location, "Creating JWT token for Guest Code", identifierType)
	}

	// Fantastic.
	return token, nil
}

// guestCodeClaims builds the JWT claims that a guest sign-in code carries
func guestCodeClaims(identity *model.Identity, identifierType string, identifier string, expires int64) jwt.MapClaims {

	claims := jwt.MapClaims{
		"exp": expires,        // expiration
		"T":   identifierType, // Identifier Type
		"A":   identifier,     // Identifier (Address)
	}

	// An Identity that already exists rides along so the code re-attaches to it
	if identity == nil {
		return claims
	}

	if identity.IdentityID.IsZero() {
		return claims
	}

	claims["I"] = identity.IdentityID.Hex() // Identity ID
	return claims
}

// calcActorDetails fills this Identity's actor, handle, name, and icon from its ActivityPub profile
func (service *Identity) calcActorDetails(identity *model.Identity) error {

	const location = "service.Identity.calcActorDetails"

	// A handle that is not yet bound to an actor is resolved here (legacy rows, WEBFINGER identifiers)
	if identity.NotHasActivityPubActor() {

		if identity.NotHasWebfingerUsername() {
			return nil
		}

		actor, err := service.activityService.GetActor(identity.WebfingerUsername)

		if err != nil {
			return derp.Wrap(err, location, "Resolving WebFinger username", identity.WebfingerUsername)
		}

		applyActor(identity, actor)
		return nil
	}

	// RULE: A routine save stays off the network. The actor is loaded only while a detail is missing.
	if identity.HasWebfingerUsername() && (identity.Name != "") {
		return nil
	}

	// Otherwise, load the actor from the network to confirm the Webfinger results are not malicious
	actor, err := service.activityService.GetActor(identity.ActivityPubActor)

	if err != nil {
		return derp.Wrap(err, location, "Loading ActivityPub Actor", identity.ActivityPubActor)
	}

	applyActor(identity, actor)
	return nil
}

// applyActor copies an actor's id, handle, name, and icon onto the Identity, keeping a name and icon already set
func applyActor(identity *model.Identity, actor streams.Document) {

	// Keeping the name and icon already set prevents a malicious WebFinger result from
	// fraudulently claiming ownership of an account.
	identity.ActivityPubActor = actor.ID()
	identity.WebfingerUsername = actorHandle(actor)

	if identity.Name == "" {
		identity.Name = actor.Name()
	}

	if identity.IconURL == "" {
		identity.IconURL = actor.Icon().Href()
	}
}

// actorHandle returns the actor's own @username@host handle, or empty if the actor has no preferredUsername
func actorHandle(actor streams.Document) string {

	// UsernameOrID falls back to the bare id, which is a URL, not a handle
	if handle := actor.UsernameOrID(); strings.HasPrefix(handle, "@") {
		return handle
	}

	return ""
}

// calcName picks a default display name for an Identity that has none
func calcName(identity *model.Identity) {

	if identity.Name != "" {
		return
	}

	if identity.HasWebfingerUsername() {
		identity.Name = identity.WebfingerUsername
		return
	}

	identity.Name = identity.EmailAddress
}

// uniquify takes duplicate Identitifiers from any other Identities
// and merges their privileges with the provided Identity.
func (service *Identity) uniquify(session data.Session, identity *model.Identity) error {

	const location = "service.Identity.uniquify"

	// Load the other Identities that share one of my identifiers
	others, err := service.otherIdentities(session, identity)

	if err != nil {
		return derp.Wrap(err, location, "Loading Identities", identity.IdentityID)
	}

	// RULE: An owned Identity keeps its identifiers, so a guest that shares one gives it up (BUG-314)
	if identity.IsGuest() {
		for _, other := range others {
			if other.IsOwned() {
				removeSharedIdentifiers(identity, &other)
			}
		}
	}

	// Take Privileges that match my Identifiers from other
	privileges, err := service.privilegeService.RangeByIdentifiers(session, identity.EmailAddress, identity.WebfingerUsername, identity.ActivityPubActor)

	if err != nil {
		return derp.Wrap(err, location, "Loading Privileges", identity.IdentityID)
	}

	// Identities whose stored PrivilegeIDs go stale when a Privilege leaves them
	previousOwners := make(map[primitive.ObjectID]struct{})

	// Link the current identity to each Privilege listed
	for privilege := range privileges {

		if !privilege.IdentityID.IsZero() && (privilege.IdentityID != identity.IdentityID) {
			previousOwners[privilege.IdentityID] = struct{}{}
		}

		if err := service.privilegeService.maybeSetIdentity(session, &privilege, identity); err != nil {
			return derp.Wrap(err, location, "Linking Identity to this Privilege", privilege.PrivilegeID)
		}
	}

	// Remove my Identifiers from other Identities
	for _, other := range others {

		// RULE: Never strip an owned Identity. Its values come from its User record
		if other.IsOwned() {
			continue
		}

		if !removeSharedIdentifiers(&other, identity) {
			continue
		}

		if err := service.SaveOrDelete(session, &other, "Removed identity"); err != nil {
			derp.Report(derp.Wrap(err, location, "Uniquifying Identity", other.IdentityID))
		}
	}

	// Recalculate the stored PrivilegeIDs of every Identity that lost a Privilege
	for previousOwner := range previousOwners {

		if err := service.RefreshPrivileges(session, previousOwner); err != nil {

			// An Identity left with no identifiers was deleted above
			if derp.IsNotFound(err) {
				continue
			}

			return derp.Wrap(err, location, "Refreshing privileges of a previous owner", previousOwner)
		}
	}

	return nil
}

// otherIdentities returns every other Identity that shares an identifier with this one
func (service *Identity) otherIdentities(session data.Session, identity *model.Identity) ([]model.Identity, error) {

	identities, err := service.RangeByIdentifiers(session, identity.EmailAddress, identity.WebfingerUsername, identity.ActivityPubActor)

	if err != nil {
		return nil, derp.Wrap(err, "service.Identity.otherIdentities", "Loading Identities", identity.IdentityID)
	}

	result := make([]model.Identity, 0)

	for other := range identities {
		if other.IdentityID != identity.IdentityID {
			result = append(result, other)
		}
	}

	return result, nil
}

// removeSharedIdentifiers clears from target every identifier that source also holds, and returns TRUE if any were cleared
func removeSharedIdentifiers(target *model.Identity, source *model.Identity) bool {

	changed := false

	// RULE: An empty value is never "shared". RemoveIdentifier with "" would clear an actor whose handle is empty
	if source.EmailAddress != "" {
		changed = target.RemoveIdentifier(model.IdentifierTypeEmail, source.EmailAddress) || changed
	}

	if source.WebfingerUsername != "" {
		changed = target.RemoveIdentifier(model.IdentifierTypeWebfinger, source.WebfingerUsername) || changed
	}

	if source.ActivityPubActor != "" {
		changed = target.RemoveIdentifier(model.IdentifierTypeActivityPub, source.ActivityPubActor) || changed
	}

	return changed
}

// hostname returns the bare hostname of the Domain that owns this Identity
func (service *Identity) hostname() string {
	return uri.Hostname(service.host)
}
