package service

import (
	"html/template"
	"io/fs"
	"sort"
	"strings"
	"sync"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/form"
	"github.com/hjson/hjson-go/v4"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Registration service manages new user registrations
type Registration struct {
	templates map[string]model.Registration
	funcMap   template.FuncMap
	mutex     sync.RWMutex
}

// NewRegistration returns a fully initialized Registration service
func NewRegistration(funcMap template.FuncMap) Registration {
	return Registration{
		templates: make(map[string]model.Registration),
		funcMap:   funcMap,
	}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Add loads a registration definition from a filesystem, and adds it to the in-memory library.
func (service *Registration) Add(registrationID string, filesystem fs.FS, definition []byte) error {

	const location = "service.Registration.Add"

	log.Debug().Msg("Registration Service: adding registration: " + registrationID)

	registration := model.NewRegistration(registrationID, service.funcMap)

	// Unmarshal the file into the schema.
	if err := hjson.Unmarshal(definition, &registration); err != nil {
		return derp.Wrap(err, location, "Loading Schema", registrationID)
	}

	// RULE: An action with no steps renders an empty page, so refuse it (BUG-006164)
	for actionID, action := range registration.Actions {
		if len(action.Steps) == 0 {
			return derp.Internal(location, "Registration action has no steps. Put its steps in a 'steps' list", registrationID, actionID)
		}
	}

	// Every format name in the schema must resolve in the format registry; unrecognized
	// names are silently skipped at validation time, so reject them at load time instead.
	if err := registration.Schema.ValidateFormats(); err != nil {
		return derp.Wrap(err, location, "Registration schema uses an unrecognized format name", registrationID)
	}

	// Load all HTML templates from the filesystem
	if err := loadHTMLTemplateFromFilesystem(filesystem, registration.HTMLTemplate, service.funcMap); err != nil {
		return derp.Wrap(err, location, "Loading Registration", registrationID)
	}

	// Load all Bundles from the filesystem
	if err := populateBundles(registration.Bundles, filesystem); err != nil {
		return derp.Wrap(err, location, "Loading Bundles", registrationID)
	}

	// Keep a pointer to the filesystem resources (if present)
	if resources, err := fs.Sub(filesystem, "resources"); err == nil {
		registration.Resources = resources
	}

	// Add the registration into the service library
	service.mutex.Lock()
	defer service.mutex.Unlock()

	service.templates[registration.RegistrationID] = registration

	return nil
}

// List returns all registrations that match the provided criteria
func (service *Registration) List() []form.LookupCode {

	// Lock the data structure
	service.mutex.RLock()
	defer service.mutex.RUnlock()

	result := []form.LookupCode{}

	for _, registration := range service.templates {
		result = append(result, form.LookupCode{
			Value:       registration.RegistrationID,
			Label:       registration.Label,
			Description: registration.Description,
			Icon:        registration.Icon,
		})
	}

	// Sort registrations by Group, then Label
	sort.Slice(result, func(a int, b int) bool {
		return result[a].Group < result[b].Group
	})

	return result
}

// Load retrieves a single Registration from the database
func (service *Registration) Load(registrationID string) (model.Registration, error) {

	// Allow "empty" registration
	if registrationID == "" {
		return model.NewRegistration("", nil), nil
	}

	// READ Mutex to make multi-threaded access safe.
	service.mutex.RLock()
	defer service.mutex.RUnlock()

	// Look in the local cache first
	if registration, ok := service.templates[registrationID]; ok {
		return registration, nil
	}

	return model.NewRegistration(registrationID, nil), derp.NotFound("sevice.Registration.Load", "Registration not found", registrationID)
}

/******************************************
 * User Registration
 ******************************************/

// Validate confirms that a registration form satisfies this Domain's sign-up rules, including its secret
func (service *Registration) Validate(session data.Session, userService *User, readOnlyDomain *model.Domain, txn model.RegistrationTxn) error {

	const location = "service.Registration.Validate"

	// RULE: The form must carry the Domain's secret, when the Domain requires one.
	// Forbidden tells the caller to count this guess against the client (BUG-006150)
	if !txn.MatchesSecret(readOnlyDomain.RegistrationData.GetString("secret")) {
		return derp.Forbidden(location, wrongSecretMessage(readOnlyDomain.RegistrationID))
	}

	// RULE: The form must tick every Terms of Service checkbox that the Domain shows
	if !txn.AcceptsTerms(readOnlyDomain.RegistrationData) {
		return derp.BadRequest(location, "Please accept the Terms of Service to register.")
	}

	// Validate everything that a signed welcome token must also satisfy
	if err := service.ValidateSigned(session, userService, txn); err != nil {
		return derp.Wrap(err, location, "Validating registration")
	}

	// This form appears to be valid.
	return nil
}

// CheckInviteCode returns nil when the Domain uses the invite-code form and the code is its secret,
// and Forbidden when the code is wrong
func (service *Registration) CheckInviteCode(readOnlyDomain *model.Domain, code string) error {

	const location = "service.Registration.CheckInviteCode"

	// RULE: A Domain is required
	if readOnlyDomain == nil {
		return derp.Internal(location, "Domain must not be nil")
	}

	// RULE: Only the invite-code form's secret may be checked, so no other secret can be guessed here
	if readOnlyDomain.RegistrationID != registrationIDInviteCode {
		return derp.NotFound(location, "This site does not use invite codes")
	}

	// RULE: A wrong code is Forbidden, which tells the caller to count it against the client
	txn := model.NewRegistrationTxn()
	txn.Secret = code

	if !txn.MatchesSecret(readOnlyDomain.RegistrationData.GetString("secret")) {
		return derp.Forbidden(location, wrongSecretMessage(readOnlyDomain.RegistrationID))
	}

	// Open sesame
	return nil
}

// registrationIDInviteCode is the registrationId of the invite-only sign-up form
const registrationIDInviteCode = "register-invite-code"

// wrongSecretMessage returns the message a visitor sees when a registration form carries the wrong secret
func wrongSecretMessage(registrationID string) string {

	// Only the invite-code form asks the visitor to type its secret
	if registrationID == registrationIDInviteCode {
		return "That invite code is not correct."
	}

	return "Invalid Registration. Please try again"
}

// ValidateSigned confirms that a transaction from a signed welcome token can still create a User.
// It skips the Domain's secret: the token does not carry it, and its signature proves Validate passed.
func (service *Registration) ValidateSigned(session data.Session, userService *User, txn model.RegistrationTxn) error {

	// TODO: Once we have a single "factory" architecture, we should remove userService as an argument to this function

	const location = "service.Registration.ValidateSigned"

	// Validate basic transaction values (name, email, username, userID)
	if txn.IsInvalid() {
		return derp.BadRequest(location, "Invalid Registration. Please try again")
	}

	// RULE: Username must fit the stored length, so the welcome email names the account it creates
	if err := validateUsernameLength(txn.Username); err != nil {
		return derp.Wrap(err, location, usernameTooLongMessage)
	}

	user := model.NewUser()

	// UserID must not already exist in the database
	if userID, err := primitive.ObjectIDFromHex(txn.UserID); err != nil {
		return derp.BadRequest(location, "Invalid UserID", txn.UserID)

	} else if err := userService.LoadByID(session, userID, &user); !derp.IsNotFound(err) {
		return derp.BadRequest(location, "UserID already exists. Please try again.")
	}

	// Username must not already exist in the database
	if err := userService.LoadByUsername(session, txn.Username, &user); !derp.IsNotFound(err) {
		return derp.BadRequest(location, "Username taken. Please choose again.")
	}

	// This transaction appears to be valid.
	return nil
}

// Register creates a new User from a signed registration transaction. It does not check the Domain's
// secret, so a caller without a signed token must call Validate first. emailProved says whether the
// transaction arrived through a link mailed to its address, which is what verifies the User's email.
func (service *Registration) Register(session data.Session, groupService *Group, userService *User, readOnlyDomain *model.Domain, txn model.RegistrationTxn, emailProved bool) (model.User, error) {

	const location = "service.Registration.Register"

	// Get the domain and registration information
	registration, err := service.Load(readOnlyDomain.RegistrationID)

	if err != nil {
		return model.User{}, derp.Wrap(err, location, "Loading registration")
	}

	if registration.IsZero() {
		return model.User{}, derp.NotFound(location, "Registration not found")
	}

	// Validate the transaction
	if err := service.ValidateSigned(session, userService, txn); err != nil {
		return model.User{}, derp.Wrap(err, location, "Invalid Registration Transaction")
	}

	// Copy Transaction data into a new User object
	user, err := newRegisteredUser(txn)

	if err != nil {
		return model.User{}, derp.Wrap(err, location, "Creating User from registration")
	}

	service.setUserData(session, groupService, readOnlyDomain, &user, txn, registration.AllowedFields)

	// RULE: Only a welcome link proves the address.  A transaction posted with the Domain's secret
	// carries an address that nobody has mailed (BUG-006025)
	if emailProved {
		user.MarkEmailVerified()
	}

	// If defined in the registration data, set the User's Inbox Template
	if inboxTemplate := readOnlyDomain.RegistrationData.GetString("inboxTemplate"); inboxTemplate != "" {
		user.InboxTemplate = inboxTemplate
	}

	// If defined in the registration data, set the User's Inbox Template
	if outboxTemplate := readOnlyDomain.RegistrationData.GetString("outboxTemplate"); outboxTemplate != "" {
		user.OutboxTemplate = outboxTemplate
	}

	// Try to save the User to the database
	if err := userService.Save(session, &user, "Created by Online Registration"); err != nil {
		return model.User{}, derp.Wrap(err, location, "Creating new User")
	}

	// Word to your mother.
	return user, nil
}

// newRegisteredUser returns a new User that carries the registration transaction's UserID
func newRegisteredUser(txn model.RegistrationTxn) (model.User, error) {

	const location = "service.newRegisteredUser"

	// RULE: The User takes the token's UserID, so the unique _id refuses a second use of one token
	userID, err := primitive.ObjectIDFromHex(txn.UserID)

	if err != nil {
		return model.User{}, derp.BadRequest(location, "Invalid UserID", txn.UserID)
	}

	result := model.NewUser()
	result.UserID = userID

	// Wax on, wax off
	return result, nil
}

// UpdateRegistration updates an existing User with new data from a Registration Transaction
func (service *Registration) UpdateRegistration(session data.Session, groupService *Group, userService *User, readOnlyDomain *model.Domain, source string, sourceID string, txn model.RegistrationTxn) error {

	const location = "service.Registration.UpdateRegistration"

	// Get the Registration object
	registration, err := service.Load(readOnlyDomain.RegistrationID)

	if err != nil {
		return derp.Wrap(err, location, "Loading registration")
	}

	if registration.IsZero() {
		return derp.NotFound(location, "Registration not found")
	}

	// Validate the Transaction
	secret := readOnlyDomain.RegistrationData.GetString("secret")

	if secret == "" {
		return derp.NotFound(location, "This registration form requires a secret key")
	}

	if !txn.MatchesSecret(secret) {
		return derp.Forbidden(location, "Invalid Registration Transaction")
	}

	if txn.IsInvalid() {
		return derp.BadRequest(location, "Invalid Registration Transaction")
	}

	// Try to locate the user from their remote ID
	user := model.NewUser()
	err = userService.LoadByMapID(session, source, sourceID, &user)

	// If not found, then create a new User
	if derp.IsNotFound(err) {
		if _, inner := service.Register(session, groupService, userService, readOnlyDomain, txn, false); inner != nil {
			return derp.Wrap(inner, location, "Creating new User from registration transaction")
		}
		return nil
	}

	// Squalk all other errors
	if err != nil {
		return derp.Wrap(err, location, "Loading user", source, sourceID)
	}

	// Update user data from the transaction
	service.setUserData(session, groupService, readOnlyDomain, &user, txn, registration.AllowedFields)

	// Try to save the User to the database
	if err := userService.Save(session, &user, "Created by Online Registration"); err != nil {
		return derp.Wrap(err, location, "Creating new User")
	}

	// Word to your mother.
	return nil
}

// setUserData copies all allowed fields from the Transaction into the User, and silently warns if any field names are not recognized
func (service *Registration) setUserData(session data.Session, groupService *Group, readOnlyDomain *model.Domain, user *model.User, txn model.RegistrationTxn, allowedFields []string) {

	const location = "service.Registration.setUserData"

	for _, fieldName := range allowedFields {

		switch fieldName {

		case "displayName":

			if txn.DisplayName != "" {
				user.DisplayName = txn.DisplayName
			}

		case "emailAddress":

			if txn.EmailAddress != "" {
				user.EmailAddress = txn.EmailAddress
			}

		case "username":

			if txn.Username != "" {
				user.Username = txn.Username
			}

		case "password":
			// RULE: A welcome token never carries a password, so a new User sets one after the link.
			// The case stays so that a Template that still lists "password" is not reported.

		case "stateId":

			if txn.StateID != "" {
				user.StateID = txn.StateID
			}

		case "inboxTemplate":

			if txn.InboxTemplate != "" {
				user.InboxTemplate = txn.InboxTemplate
			}

		case "outboxTemplate":

			if txn.OutboxTemplate != "" {
				user.OutboxTemplate = txn.OutboxTemplate
			}

		case "addGroups":
			service.addGroups(session, groupService, user, txn.AddGroups)

		case "removeGroups":
			service.removeGroups(session, groupService, user, txn.RemoveGroups)

		default:
			derp.Report(derp.Internal(location, "Unknown field", fieldName))
		}
	}

	// Settings from the Domain override any other settings

	if stateID := readOnlyDomain.RegistrationData.GetString("stateId"); stateID != "" {
		user.StateID = stateID
	}

	if inboxTemplate := readOnlyDomain.RegistrationData.GetString("inboxTemplate"); inboxTemplate != "" {
		user.InboxTemplate = inboxTemplate
	}

	if outboxTemplate := readOnlyDomain.RegistrationData.GetString("outboxTemplate"); outboxTemplate != "" {
		user.OutboxTemplate = outboxTemplate
	}

	// Group settings from the Domain.  "Add to Group..." saves to addGroups (BUG-006145)
	service.addGroups(session, groupService, user, readOnlyDomain.RegistrationData.GetString("addGroups"))
	service.removeGroups(session, groupService, user, readOnlyDomain.RegistrationData.GetString("removeGroups"))
}

// addGroups adds a User to each listed Group (using either the group.GroupID or the group.Token)
func (service *Registration) addGroups(session data.Session, groupService *Group, user *model.User, groupIDs string) {

	const location = "service.Registration.addGroups"

	for _, token := range strings.Split(groupIDs, ",") {

		// RULE: Skip the empty entry that a stray comma leaves
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}

		// RULE: A Group that will not load is reported and skipped, so a deleted Group
		// never blocks a registration (BUG-006145)
		group := model.NewGroup()
		if err := groupService.LoadByToken(session, token, &group); err != nil {
			derp.Report(derp.Wrap(err, location, "Loading group", token))
			continue
		}

		// Add the User to the Group
		user.AddGroup(group.GroupID)
	}
}

// removeGroups removes a User from each listed Group (using either the group.GroupID or the group.Token)
func (service *Registration) removeGroups(session data.Session, groupService *Group, user *model.User, groupIDs string) {

	const location = "service.Registration.removeGroups"

	for _, token := range strings.Split(groupIDs, ",") {

		// RULE: Skip the empty entry that a stray comma leaves
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}

		// RULE: A Group that will not load is reported and skipped, so a deleted Group
		// never blocks a registration (BUG-006145)
		group := model.NewGroup()
		if err := groupService.LoadByToken(session, token, &group); err != nil {
			derp.Report(derp.Wrap(err, location, "Loading group", token))
			continue
		}

		// Remove the User from the Group
		user.RemoveGroup(group.GroupID)
	}
}
