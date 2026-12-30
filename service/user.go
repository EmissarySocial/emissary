package service

import (
	"iter"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/tools/camper"
	"github.com/EmissarySocial/emissary/tools/parse"
	"github.com/EmissarySocial/emissary/tools/random"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/digit"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/convert"
	"github.com/benpate/rosetta/first"
	"github.com/benpate/rosetta/html"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/schema/format"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/steranko"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// User manages all interactions with the User collection
type User struct {
	activityService         *ActivityStream
	annotationService       *Annotation
	attachmentService       *Attachment
	bookmarkService         *Bookmark
	circleService           *Circle
	collectionService       *Collection
	connectionService       *Connection
	emailService            *DomainEmail
	domainService           *Domain
	folderService           *Folder
	followerService         *Follower
	followingService        *Following
	identityService         *Identity
	importService           *Import
	inboxService            *Inbox
	jwtService              *JWT
	keyService              *EncryptionKey
	keyPackageService       *KeyPackage
	merchantAccountService  *MerchantAccount
	newsFeedService         *NewsFeed
	notificationService     *Notification
	oauthUserTokenService   *OAuthUserToken
	objectService           *Object
	outboxService           *Outbox
	outbox2Service          *Outbox2
	privilegeService        *Privilege
	productService          *Product
	pushSubscriptionService *PushSubscription
	responseService         *Response
	ruleService             *Rule
	ruleSuppressionService  *RuleSuppression
	searchResultService     *SearchResult
	searchTagService        *SearchTag
	steranko                func(data.Session) *steranko.Steranko
	streamService           *Stream
	tagFollowService        *TagFollow
	userConnectionService   *UserConnection
	templateService         *Template
	queue                   *queue.Queue
	sseUpdateChannel        chan<- realtime.Message
	host                    string
	hostname                string
}

// NewUser returns a fully populated User service
func NewUser() User {
	return User{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *User) Refresh(factory *Factory) {

	service.activityService = factory.ActivityStream()
	service.annotationService = factory.Annotation()
	service.attachmentService = factory.Attachment()
	service.bookmarkService = factory.Bookmark()
	service.circleService = factory.Circle()
	service.collectionService = factory.Collection()
	service.connectionService = factory.Connection()
	service.domainService = factory.Domain()
	service.emailService = factory.Email()
	service.folderService = factory.Folder()
	service.followerService = factory.Follower()
	service.followingService = factory.Following()
	service.identityService = factory.Identity()
	service.importService = factory.Import()
	service.inboxService = factory.Inbox()
	service.jwtService = factory.JWT()
	service.keyPackageService = factory.KeyPackage()
	service.merchantAccountService = factory.MerchantAccount()
	service.newsFeedService = factory.NewsFeed()
	service.notificationService = factory.Notification()
	service.keyService = factory.EncryptionKey()
	service.oauthUserTokenService = factory.OAuthUserToken()
	service.objectService = factory.Object()
	service.outboxService = factory.Outbox()
	service.outbox2Service = factory.Outbox2()
	service.privilegeService = factory.Privilege()
	service.productService = factory.Product()
	service.pushSubscriptionService = factory.PushSubscription()
	service.responseService = factory.Response()
	service.searchTagService = factory.SearchTag()
	service.ruleService = factory.Rule()
	service.ruleSuppressionService = factory.RuleSuppression()
	service.searchResultService = factory.SearchResult()
	service.steranko = factory.Steranko
	service.streamService = factory.Stream()
	service.tagFollowService = factory.TagFollow()
	service.userConnectionService = factory.UserConnection()
	service.templateService = factory.Template()
	service.sseUpdateChannel = factory.SSEUpdateChannel()
	service.queue = factory.Queue()

	service.host = factory.Host()
	service.hostname = factory.Hostname()

}

// Hostname returns the domain-only name (no protocol)
func (service *User) Hostname() string {
	return uri.Hostname(service.host)
}

// Host returns the host (with protocol)
func (service *User) Host() string {
	return service.host
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the mongo collection where Users are stored
func (service *User) collection(session data.Session) data.Collection {
	return session.Collection("User")
}

// followerCollection returns the mongo collection where Followers are stored
func (service *User) followerCollection(session data.Session) data.Collection {
	return session.Collection("Follower")
}

// followingCollection returns the mongo collection where Following records are stored
func (service *User) followingCollection(session data.Session) data.Collection {
	return session.Collection("Following")
}

// ruleCollection returns the mongo collection where Rules are stored
func (service *User) ruleCollection(session data.Session) data.Collection {
	return session.Collection("Rule")
}

// Count returns the number of Users who match the provided criteria
func (service User) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// List returns an iterator containing all of the Users who match the provided criteria
func (service *User) List(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {
	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// Range returns an iterator containing all of the Users who match the provided criteria
func (service *User) Range(session data.Session, criteria exp.Expression, options ...option.Option) (iter.Seq[model.User], error) {

	iter, err := service.List(session, criteria, options...)

	if err != nil {
		return nil, derp.Wrap(err, "service.User.Range", "Creating iterator", criteria)
	}

	return RangeFunc(iter, model.NewUser), nil
}

// Query returns an slice containing all of the Users who match the provided criteria
func (service *User) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.User, error) {
	result := make([]model.User, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// Load retrieves an User from the database
func (service *User) Load(session data.Session, criteria exp.Expression, result *model.User, options ...option.Option) error {
	if err := service.collection(session).Load(notDeleted(criteria), result, options...); err != nil {
		return derp.Wrap(err, "service.User.Load", "Loading User", criteria)
	}

	return nil
}

// Save adds/updates an User in the database
func (service *User) Save(session data.Session, user *model.User, note string) error {

	const location = "service.User.Save"

	// RULE: EmailAddress is required
	if user.EmailAddress == "" {
		return derp.BadRequest(location, "EmailAddress is required", user.UserID)
	}

	// RULE: IF the display name is empty, then try the username and email address
	if user.DisplayName == "" {

		if user.Username != "" {
			user.DisplayName = user.Username
		} else if user.EmailAddress != "" {
			user.DisplayName, _, _ = strings.Cut(user.EmailAddress, "@")
		} else {
			user.DisplayName = "New User"
		}
	}

	// RULE: Set DEFAULT inbox/outbox values based on the Theme
	theme := service.domainService.Theme()

	if user.InboxTemplate == "" {
		user.InboxTemplate = theme.DefaultInbox
	}

	if user.OutboxTemplate == "" {
		user.OutboxTemplate = theme.DefaultOutbox
	}

	isNew := user.IsNew()

	// Special steps to take on initial creation
	if isNew {

		// RULE: If the username is empty, then try to automatically generate one
		if err := service.CalcNewUsername(session, user); err != nil {
			return derp.Wrap(err, location, "Calculating username", user.UserID)
		}
	}

	// RULE: Normalize against the outbox Template's `data` rules, so a format it declares
	// holds here too, instead of UserSchema's no-html default (see AGENTS.md)
	userSchema := service.Schema()

	// RULE: Denormalize the tag URL from the outbox Template and extract #hashtags from profile
	// fields.  Linkification itself happens at render time (User.SummaryHTML), not here, because
	// statusMessage stores raw Markdown that is rendered to HTML at display time.
	if template, err := service.templateService.Load(user.OutboxTemplate); err == nil {
		user.TagURL = template.TagURL
		userSchema = schema.New(model.UserSchemaForTemplate(template.Schema))

		if len(template.TagPaths) > 0 {
			service.CalculateTags(session, user)
		}
	}

	// RULE: normalize BEFORE ValidateUsername, so uniqueness is checked against the
	// username as it will be STORED. Otherwise an over-length name could pass against
	// its full form, then truncate into a collision with an existing account.
	rewrites, err := userSchema.Normalize(user)

	if err != nil {
		return derp.Wrap(err, location, "Invalid User Data", user.UserID)
	}

	if len(rewrites) > 0 {
		log.Debug().Strs("rewrites", rewrites).Str("userId", user.UserID.Hex()).Msg("User values normalized during save")
	}

	// Guarantee that the (normalized) username is unique, and fits formatting rules.
	if err := service.ValidateUsername(session, user.UserID, user.Username); err != nil {
		return derp.Wrap(err, location, "Username is invalid", user.UserID)
	}

	// RULE: A hidden profile is never indexed, so turning off isPublic turns off isIndexable too
	if !user.IsPublic {
		user.IsIndexable.Set(false)
	}

	// RULE: A hidden profile cannot be bridged to Bluesky
	if err := validateBlueskyBridge(user); err != nil {
		return derp.Wrap(err, location, "Validating Bluesky bridge", user.UserID)
	}

	// RULE: Set ProfileURL to the hostname + the UserID
	user.ProfileURL = service.host + "/@" + user.UserID.Hex()

	// RULE: If password reset has already expired, then clear the reset code
	if (user.PasswordReset.ExpireDate > 0) && (user.PasswordReset.ExpireDate < time.Now().Unix()) {
		user.PasswordReset.AuthCode = ""
	}

	// Fingerprint the public actor document to detect profile changes worth federating.
	// An empty stored fingerprint (pre-feature record) counts as changed: better one chatty
	// Update per user during the transition than a missed one (PROFILE-UPDATE-FEDERATION.md D-6).
	newFingerprint, err := user.CalcProfileFingerprint()

	if err != nil {
		return derp.Wrap(err, location, "Calculating profile fingerprint", user.UserID)
	}

	// This comparison MUST happen before the assignment below, and cannot move down to the
	// `if profileChanged` that consumes it: once ProfileFingerprint holds newFingerprint the two
	// are equal by construction, and profile updates would silently stop federating.
	profileChanged := (user.ProfileFingerprint != newFingerprint) && !isNew //nolint:scopeguard // must be read before the assignment below
	user.ProfileFingerprint = newFingerprint

	// RULE: Only an owner can be the primary user, and there is only one
	if err := service.applyPrimaryUser(session, user); err != nil {
		return derp.Wrap(err, location, "Applying primary user rules", user.UserID)
	}

	// Try to save the User record to the database
	if err := service.collection(session).Save(user, note); err != nil {
		return derp.Wrap(err, location, "Saving User", user.UserID, note)
	}

	// RULE: Take these actions when setting up a new user
	if isNew {

		// RULE: Create a new encryption key for this user
		if _, err := service.keyService.Create(session, model.EncryptionKeyTypeUser, user.UserID, model.EncryptionKeyAlgorithmRSA); err != nil {
			return derp.Wrap(err, location, "Creating encryption key for User", user.UserID, note)
		}

		// RULE: Create default folders for this user
		if err := service.folderService.CreateDefaultFolders(session, user.UserID); err != nil {
			return derp.Wrap(err, location, "Creating default folders for User", user.UserID, note)
		}

		// RULE: Create the Streams that this user's outbox Template starts every profile with
		if err := service.streamService.CreateDefaultChildrenForUser(session, user); err != nil {
			return derp.Wrap(err, location, "Creating default children for User", user.UserID)
		}
	}

	// Handle Bluesky bridging opt-in/out
	if err := service.connectBluesky(session, user); err != nil {
		return derp.Wrap(err, location, "Updating bridge settings", user.UserID, note)
	}

	// Set AttributedTo value
	service.streamService.SetAttributedTo(user)

	// RULE: Federate profile changes to followers via an ActivityPub Update (post-commit)
	if profileChanged {
		if err := service.sendProfileUpdate(session, user); err != nil {
			return derp.Wrap(err, location, "Sending profile Update", user.UserID)
		}
	}

	// RULE: The Domain records whether it has a primary user, so every page can read it from the cache.
	// This is the last step that can fail, because a Domain save is published before the commit (BUG-176)
	if err := service.recordPrimaryUser(session, user); err != nil {
		return derp.Wrap(err, location, "Recording the primary user", user.UserID)
	}

	// RULE: Index the User after the commit, and their Streams too when their opt-out changes
	service.searchResultService.QueueIndexUser(session, user.UserID)

	if user.IsIndexable.IsChanged() {
		service.searchResultService.QueueIndexUserStreams(session, user.UserID)
	}

	// Notify SSE clients that this User has been updated
	service.sseUpdateChannel <- realtime.NewMessage_Updated(user.UserID)

	// Success!
	return nil
}

/******************************************
 * Generic Data Functions
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *User) ObjectType() string {
	return "User"
}

// ObjectNew returns a fully initialized model.User as a data.Object.
func (service *User) ObjectNew() data.Object {
	result := model.NewUser()
	return &result
}

// ObjectID returns the primary key of the provided User object
func (service *User) ObjectID(object data.Object) primitive.ObjectID {

	if user, ok := object.(*model.User); ok {
		return user.UserID
	}

	return primitive.NilObjectID
}

// ObjectQuery populates the result value with all Users who match the provided criteria
func (service *User) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return service.collection(session).Query(result, notDeleted(criteria), options...)
}

// ObjectLoad retrieves a single User who matches the provided criteria, as a data.Object
func (service *User) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewUser()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave saves the provided User object to the database
func (service *User) ObjectSave(session data.Session, object data.Object, note string) error {
	if user, ok := object.(*model.User); ok {
		return service.Save(session, user, note)
	}
	return derp.Internal("service.User.ObjectSave", "Invalid object type", object)
}

// ObjectDelete removes the provided User object from the database (virtual delete)
func (service *User) ObjectDelete(session data.Session, object data.Object, note string) error {
	if user, ok := object.(*model.User); ok {
		return service.Delete(session, user, note)
	}
	return derp.Internal("service.User.ObjectDelete", "Invalid object type", object)
}

// ObjectUserCan always returns Unauthorized: Users are never edited through the generic data.Object path
func (service *User) ObjectUserCan(object data.Object, authorization model.Authorization, action string) error {
	return derp.Unauthorized("service.User.ObjectUserCan", "Not Authorized")
}

// Schema returns the validating schema for User objects
func (service *User) Schema() schema.Schema {
	return schema.New(model.UserSchema())
}

/******************************************
 * Custom Queries
 ******************************************/

// RangeAll returns an iterator containing every User in the database
func (service *User) RangeAll(session data.Session) (iter.Seq[model.User], error) {
	return service.Range(session, exp.All())
}

// ListUsernameOrOwner returns an iterator of all Users who are owners OR match the provided username in any letter case
func (service *User) ListUsernameOrOwner(session data.Session, username string) (data.Iterator, error) {
	return service.List(session, exp.Equal("isOwner", true).OrEqual("username", username), option.CaseSensitive(false))
}

// ListOwners returns an iterator of all Users who are marked as owners
func (service *User) ListOwners(session data.Session) (data.Iterator, error) {
	return service.List(session, exp.Equal("isOwner", true))
}

// ListOwnersAsSlice returns a slice of UserSummaries for all Users who are marked as owners
func (service *User) ListOwnersAsSlice(session data.Session) ([]model.UserSummary, error) {

	// RULE: A failed query is an error, never "this server has no owners"
	it, err := service.ListOwners(session)

	if err != nil {
		return nil, derp.Wrap(err, "service.User.ListOwnersAsSlice", "Listing owners")
	}

	return slices.Collect(RangeFunc(it, model.NewUserSummary)), nil
}

// RangeByGroup returns an iterator of all Users that match a provided groupID
func (service *User) RangeByGroup(session data.Session, group primitive.ObjectID) (iter.Seq[model.User], error) {
	return service.Range(session, exp.Equal("groupIds", group))
}

// LoadByID loads a single model.User object that matches the provided userID
func (service *User) LoadByID(session data.Session, userID primitive.ObjectID, result *model.User) error {
	criteria := exp.Equal("_id", userID)
	return service.Load(session, criteria, result)
}

// LoadByMapID loads a single model.User object that matches the provided mapID key/value
func (service *User) LoadByMapID(session data.Session, key string, value string, result *model.User) error {
	criteria := exp.Equal("mapIds."+key, value)
	return service.Load(session, criteria, result)
}

// LoadByProfileURL loads a single model.User object that matches the provided profile URL
func (service *User) LoadByProfileURL(session data.Session, profileUrl string, result *model.User) error {
	criteria := exp.Equal("profileUrl", profileUrl)
	return service.Load(session, criteria, result, option.CaseSensitive(false))
}

// LoadByUsername loads a single model.User object that matches the provided username
func (service *User) LoadByUsername(session data.Session, username string, result *model.User) error {
	criteria := exp.Equal("username", username)
	return service.Load(session, criteria, result, option.CaseSensitive(false))
}

// LoadByUsernameOrEmail loads a single model.User object that matches the provided username or email address
func (service *User) LoadByUsernameOrEmail(session data.Session, usernameOrEmail string, result *model.User) error {
	criteria := exp.Equal("username", usernameOrEmail).OrEqual("emailAddress", usernameOrEmail)
	err := service.Load(session, criteria, result, option.CaseSensitive(false))

	return err
}

// LoadByEmail loads a single model.User object that matches the provided email address
func (service *User) LoadByEmail(session data.Session, email string, result *model.User) error {
	criteria := exp.Equal("emailAddress", email)
	err := service.Load(session, criteria, result, option.CaseSensitive(false))

	return err
}

// HasVerifiedEmailAddress returns TRUE when any User has proved, through a mailed link, that they hold this address
func (service *User) HasVerifiedEmailAddress(session data.Session, emailAddress string) (bool, error) {

	const location = "service.User.HasVerifiedEmailAddress"

	// RULE: An empty address belongs to no one
	if model.NormalizeEmailAddress(emailAddress) == "" {
		return false, nil
	}

	// Two Users may share an address, so every User that holds it is checked
	users, err := service.Range(session, exp.Equal("emailAddress", emailAddress), option.CaseSensitive(false))

	if err != nil {
		return false, derp.Wrap(err, location, "Loading Users by email address")
	}

	for user := range users {
		if user.HasVerifiedEmail() {
			return true, nil
		}
	}

	return false, nil
}

// LoadByToken loads the single model.User that matches the provided token, which
// may be either an ObjectID or a username
func (service *User) LoadByToken(session data.Session, token string, result *model.User) error {

	// If the token is an ObjectID then try that first.
	if userID, err := primitive.ObjectIDFromHex(token); err == nil {
		return service.LoadByID(session, userID, result)
	}

	// Otherwise, use the token as a username
	return service.LoadByUsername(session, token, result)
}

// LoadByResetCode loads a single model.User, but only when the provided password reset code is valid
func (service *User) LoadByResetCode(session data.Session, userID string, code string, user *model.User) error {

	const location = "service.User.LoadByResetCode"

	// Try to find the user by ID
	if err := service.LoadByToken(session, userID, user); err != nil {
		return derp.Wrap(err, location, "Loading User by ID", userID)
	}

	// If the password reset is not valid, then return an "Unauthorized" error
	if !user.PasswordReset.IsValid(code) {
		return derp.Unauthorized(location, "Invalid password reset code", userID, code)
	}

	// No Error means success
	return nil
}

// QueryBlockedActors returns all local Users that the provided User has blocked.
// TODO: MEDIUM: this function is wickedly inefficient; should probably use a RuleFilter here.
func (service *User) QueryBlockedActors(session data.Session, userID primitive.ObjectID, criteria exp.Expression) ([]model.User, error) {

	const location = "service.User.QueryBlockedActors"

	// Query all rules
	rules, err := service.ruleService.QueryBlockedActors(session, userID)

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying rules")
	}

	// Extract the blocked userIDs
	blockedUserIDs, err := service.blockedLocalUserIDs(session, rules)

	if err != nil {
		return nil, derp.Wrap(err, location, "Resolving blocked actors")
	}

	// RULE: Rules that block no local User find no one
	if len(blockedUserIDs) == 0 {
		return []model.User{}, nil
	}

	// Query all users
	return service.Query(session, criteria.AndIn("_id", blockedUserIDs), option.SortAsc("createDate"))
}

// blockedLocalUserIDs returns the IDs of the local Users that the provided ACTOR rules block
func (service *User) blockedLocalUserIDs(session data.Session, rules []model.Rule) ([]primitive.ObjectID, error) {

	result := make([]primitive.ObjectID, 0, len(rules))

	for _, rule := range rules {

		// The MatchKey holds the resolved actor URL; the Trigger is what the User typed
		actorURL := first.String(strings.TrimPrefix(rule.MatchKey, model.RuleTypeActor+":"), rule.Trigger)
		userID, err := service.ParseProfileURL(session, actorURL)

		// RULE: Actors on other servers, and usernames no one holds, are not local Users
		if derp.IsBadRequest(err) || derp.IsNotFound(err) {
			continue
		}

		if err != nil {
			return nil, derp.Wrap(err, "service.User.blockedLocalUserIDs", "Parsing actor URL", actorURL)
		}

		result = append(result, userID)
	}

	return result, nil
}

/******************************************
 * Custom Actions
 ******************************************/

// CalcNewUsername generates a unique username for a new User, derived from their
// display name or email address, appending a random slug on collisions.
func (service *User) CalcNewUsername(session data.Session, user *model.User) error {

	// If the User has a valid username, then there's nothing to do.
	if user.Username != "" {
		return nil
	}

	// Calculate the new base username
	base := first.String(user.DisplayName, user.EmailAddress, user.UserID.Hex())
	base = strings.ToLower(base)
	base = strings.ReplaceAll(base, " ", "")
	base = strings.ReplaceAll(base, ".", "")
	base, _, _ = strings.Cut(base, "@")

	// RULE: A name that cleans down to nothing ("...", "@ann") falls back to the User's ID
	if base == "" {
		base = user.UserID.Hex()
	}

	// Try to use the preferred username with no slug
	exists, err := service.UsernameExists(session, user.UserID, base)

	if err != nil {
		return derp.Wrap(err, "service.User.CalcNewUsername", "Checking username", base)
	}

	if !exists {
		user.Username = base
		return nil
	}

	// Otherwise, try slug values until we find a unique username (31 attempts)
	for i := 1; i < 32; i++ {
		slug := random.GenerateInt(1000, 9999)
		username := base + strconv.Itoa(slug)

		exists, err := service.UsernameExists(session, user.UserID, username)

		if err != nil {
			return derp.Wrap(err, "service.User.CalcNewUsername", "Checking username", username)
		}

		if !exists {
			user.Username = username
			return nil
		}
	}

	// Okay, this sucks, but we need to call it here.  Return error.
	return derp.Internal("service.User.CalcUsername", "Unable to generate a unique username", user.UserID)
}

// ValidateUsername returns an error unless the provided username is present, unreserved,
// well-formatted, and unique among all other Users.
func (service *User) ValidateUsername(session data.Session, userID primitive.ObjectID, username string) error {

	const location = "service.User.ValidateUsername"

	switch username {

	// RULE: Username is required
	case "":
		return derp.BadRequest(location, "Username is required", username)

	// RULE: Reserved names cannot be used
	case
		"admin",
		"administrator",
		"application",
		"guest",
		"identity",
		"me",
		"owner",
		"root",
		"search",
		"service",
		"system",
		"test",
		"user":

		return derp.BadRequest(location, "Username is not allowed", username)
	}

	// RULE: Username must be at least 3 characters
	if len(username) < 3 {
		return derp.BadRequest(location, "Username must be at least 3 characters", username)
	}

	// RULE: Username must fit the stored length, which would otherwise truncate it (BUG-006139)
	if err := validateUsernameLength(username); err != nil {
		return derp.Wrap(err, location, usernameTooLongMessage)
	}

	// RULE: Username can only contain letters, numbers, and underscores
	if _, err := format.Username("")(username); err != nil {
		return derp.Wrap(err, location, "Username must contain only: letters, numbers, and underscores.", username)
	}

	// RULE: Username must be unique
	exists, err := service.UsernameExists(session, userID, username)

	if err != nil {
		return derp.Wrap(err, location, "Checking username", username)
	}

	if exists {
		return derp.BadRequest(location, "Username is already in use", username)
	}

	// RULE: Username must not match a Stream token, because both are acct: handles (see AGENTS.md)
	stream := model.NewStream()
	err = service.streamService.Load(session, exp.Equal("token", username), &stream, option.CaseSensitive(false))

	if err == nil {
		return derp.BadRequest(location, "Username is already in use by a page", username)
	}

	if !derp.IsNotFound(err) {
		return derp.Wrap(err, location, "Loading Stream by token", username)
	}

	return nil
}

// usernameTooLongMessage tells a visitor the most characters a username can hold
var usernameTooLongMessage = "Username must be " + strconv.Itoa(model.UsernameMaxLength) + " characters or fewer"

// validateUsernameLength returns a BadRequest error when a username is longer than the User schema stores
func validateUsernameLength(username string) error {

	if utf8.RuneCountInString(username) > model.UsernameMaxLength {
		return derp.BadRequest("service.validateUsernameLength", usernameTooLongMessage)
	}

	return nil
}

// UsernameExists returns TRUE if another User holds the provided username in any letter case
func (service *User) UsernameExists(session data.Session, userID primitive.ObjectID, username string) (bool, error) {
	user := model.NewUser()

	criteria := exp.Equal("username", username).
		AndNotEqual("_id", userID)

	// RULE: Compare without regard to case, as every lookup by username does (BUG-006020).
	// Only "not found" means the name is free; a failed lookup is not an answer.
	if err := service.Load(session, criteria, &user, option.CaseSensitive(false)); err != nil {

		if derp.IsNotFound(err) {
			return false, nil
		}

		return false, derp.Wrap(err, "service.User.UsernameExists", "Loading User by username", username)
	}

	// Taken. Pick another one, friend.
	return true, nil
}

// CalcFollowerCount recalculates the denormalized follower count for the provided User
func (service *User) CalcFollowerCount(session data.Session, userID primitive.ObjectID) error {

	const location = "service.User.CalcFollowerCount"

	// RULE: If UserID is zero, this is a domain actor that doesn't need to be calc'ed
	if userID.IsZero() {
		return nil
	}

	// Inside a transaction, the count waits for the commit
	if service.recountAfterCommit(session, userID) {
		return nil
	}

	userCollection := service.collection(session)
	followersCollection := service.followerCollection(session)
	if err := queries.SetFollowersCount(userCollection, followersCollection, userID); err != nil {
		return derp.Wrap(err, location, "Counting `Follower` records", userID)
	}

	return nil
}

// CalcFollowingCount recalculates the denormalized following count for the provided User
func (service *User) CalcFollowingCount(session data.Session, userID primitive.ObjectID) error {

	const location = "service.User.CalcFollowingCount"

	// RULE: Only a real User has a following count to set
	if userID.IsZero() {
		return nil
	}

	// Inside a transaction, the count waits for the commit
	if service.recountAfterCommit(session, userID) {
		return nil
	}

	userCollection := service.collection(session)
	followingCollection := service.followingCollection(session)

	if err := queries.SetFollowingCount(userCollection, followingCollection, userID); err != nil {
		return derp.Wrap(err, location, "Counting `Following` records", userID)
	}

	return nil
}

// CalcRuleCount recalculates the denormalized rule count for the provided User
func (service *User) CalcRuleCount(session data.Session, userID primitive.ObjectID) error {

	const location = "service.User.CalcRuleCount"

	// RULE: We only need to count rules owned by a specific user.
	if userID.IsZero() {
		return nil
	}

	// Inside a transaction, the count waits for the commit
	if service.recountAfterCommit(session, userID) {
		return nil
	}

	userCollection := service.collection(session)
	rulesCollection := service.ruleCollection(session)

	if err := queries.SetRuleCount(userCollection, rulesCollection, userID); err != nil {
		return derp.Wrap(err, location, "Counting rules", userID)
	}

	return nil
}

// SetOwner creates or updates the User record matching the owner in the domain
// configuration, and clears the owner flag from every other User.
func (service *User) SetOwner(session data.Session, owner config.Owner) error {

	const location = "service.User.SetOwner"

	// If there is no owner data, then do not create/update an owner record.
	if owner.IsEmpty() {
		return nil
	}

	// Try to read the owner from the database
	users, err := service.ListUsernameOrOwner(session, owner.Username)

	if err != nil {
		return derp.Wrap(err, location, "Loading owners")
	}

	found := false

	for user := model.NewUser(); users.Next(&user); user = model.NewUser() {

		// See if this user is the "owner" being added/updated, in any letter case
		isOwner := strings.EqualFold(user.Username, owner.Username)

		// Mark "found" if possible
		if isOwner {
			found = true
		}

		// If we're changing this record, then save it.
		if user.IsOwner != isOwner {
			user.IsOwner = isOwner

			if err := service.Save(session, &user, "Set Owner"); err != nil {
				return derp.Wrap(err, location, "Saving user", user.UserID)
			}
		}
	}

	// If we didn't find an owner above, then we need to create one.
	if !found {
		user := model.NewUser()
		user.DisplayName = owner.DisplayName
		user.EmailAddress = owner.EmailAddress
		user.Username = owner.Username
		user.IsOwner = true

		if err := service.Save(session, &user, "CreateOwner"); err != nil {
			return derp.Wrap(err, location, "Saving user", user.UserID)
		}
	}

	return nil
}

// DeleteImage removes the User's banner image and clears the reference to it.
func (service *User) DeleteImage(session data.Session, user *model.User, note string) error {

	const location = "service.User.DeleteImage"

	if user.ImageID.IsZero() {
		return nil
	}

	// RULE: An attachment that is already gone still has its reference cleared, or it could never be removed
	if err := service.attachmentService.DeleteByID(session, model.AttachmentObjectTypeUser, user.UserID, user.ImageID, note); err != nil && !derp.IsNotFound(err) {
		return derp.Wrap(err, location, "Deleting banner attachment", user.UserID)
	}

	user.ImageID = primitive.NilObjectID

	if err := service.Save(session, user, note); err != nil {
		return derp.Wrap(err, location, "Saving User", user.UserID)
	}

	return nil
}

// DeleteAvatar removes the User's avatar attachment and clears its reference on the User record
func (service *User) DeleteAvatar(session data.Session, user *model.User, note string) error {

	const location = "service.User.DeleteAvatar"

	// If there is no image, then there's nothing more to do.
	if user.IconID.IsZero() {
		return nil
	}

	// Delete the existing Avatar file.  RULE: one that is already gone still has its reference cleared
	if err := service.attachmentService.DeleteByID(session, model.AttachmentObjectTypeUser, user.UserID, user.IconID, note); err != nil && !derp.IsNotFound(err) {
		return derp.Wrap(err, location, "Deleting avatar attachment", user.UserID)
	}

	// Clear the reference in the User object
	user.IconID = primitive.NilObjectID
	if err := service.Save(session, user, note); err != nil {
		return derp.Wrap(err, location, "Saving User", user.UserID)
	}

	return nil
}

/******************************************
 * Email Methods
 ******************************************/

// SendPasswordResetEmail generates a password reset code that lasts one hour, and emails it to the User
func (service *User) SendPasswordResetEmail(session data.Session, user *model.User) error {

	const location = "service.User.SendPasswordResetEmail"

	// The error is RETURNED, not swallowed, so member-facing callers can say the mail
	// failed instead of pointing someone at an inbox that will never receive it. The
	// code is persisted before sending and is NOT rolled back, so it survives a retry.

	if err := service.MakeNewPasswordResetCode(session, user, model.PasswordResetDurationReset); err != nil {
		return derp.Wrap(err, location, "Making password reset", user.UserID)
	}

	if err := service.emailService.SendPasswordReset(user); err != nil {
		return derp.Wrap(err, location, "Sending password reset", user.UserID)
	}

	return nil
}

// SendInvitationEmail generates a password reset code that lasts 24 hours, and emails it to a new
// User as an invitation to choose their first password
func (service *User) SendInvitationEmail(session data.Session, user *model.User) error {

	const location = "service.User.SendInvitationEmail"

	// The email states the code's lifetime, so each email mints its own (BUG-005985)
	if err := service.MakeNewPasswordResetCode(session, user, model.PasswordResetDurationWelcome); err != nil {
		return derp.Wrap(err, location, "Making password reset", user.UserID)
	}

	if err := service.emailService.SendInvitation(user); err != nil {
		return derp.Wrap(err, location, "Sending invitation", user.UserID)
	}

	// Come on in, the water's fine
	return nil
}

// NotifySigninLockout emails the account owner that their account was temporarily
// locked after repeated failed signin attempts
func (service *User) NotifySigninLockout(session data.Session, userID primitive.ObjectID) {

	const location = "service.User.NotifySigninLockout"

	// RULE: this MUST NOT change the stored password, and swallows errors so it can run
	// inline on signin. The lockout comes from unauthenticated input against a known
	// account, so resetting a credential here would be CWE-645 all over again.

	// Load the User that the locked login names
	user := model.NewUser()
	if err := service.LoadByID(session, userID, &user); err != nil {
		derp.Report(derp.Wrap(err, location, "Loading User", userID))
		return
	}

	// Notify the owner that their account is being targeted. No password reset code
	// is issued -- the credential is untouched.
	if err := service.emailService.SendUserLockout(session, &user); err != nil {
		derp.Report(derp.Wrap(err, location, "Sending user lockout email", user.UserID))
	}
}

// MakeNewPasswordResetCode generates a new password reset code (valid for the provided duration) for the provided user.
func (service *User) MakeNewPasswordResetCode(session data.Session, user *model.User, duration time.Duration) error {

	// Replace any earlier code with a new one for the User's current address
	applyNewPasswordReset(user, duration)

	// Try to save the user with the new password reset code.
	if err := service.Save(session, user, "Create Password Reset Code"); err != nil {
		return derp.Wrap(err, "service.User.MakeNewPasswordResetCode", "Saving user", user.UserID)
	}

	return nil
}

// applyNewPasswordReset gives the User a new reset code, and records the address it will be mailed to
func applyNewPasswordReset(user *model.User, duration time.Duration) {

	// RULE: Every request makes a new code, so that no code outlives the address it was mailed to (BUG-006025)
	user.PasswordReset = model.NewPasswordReset(duration)

	// Record where the code is going, so that completing the reset proves the User owns that address
	user.PasswordReset.EmailAddress = user.EmailAddress
}

/******************************************
 * WebFinger Behavior
 ******************************************/

// WebFinger returns the WebFinger resource for the User identified by the provided token
func (service *User) WebFinger(session data.Session, token string) (digit.Resource, error) {

	const location = "service.User.WebFinger"

	// Try to load the user from the database
	user := model.NewUser()
	if err := service.LoadByToken(session, token, &user); err != nil {
		return digit.Resource{}, derp.Wrap(err, location, "Loading user", token)
	}

	// RULE: non-public profiles are hidden from public discovery. WebFinger is
	// unauthenticated, so there is no requester to exempt -- this keeps "Hidden from
	// Public Servers" true at the discovery layer, like every sibling endpoint.
	if !user.IsPublic {
		return digit.Resource{}, derp.NotFound(location, "User not found", token)
	}

	// Make a WebFinger resource for this user.
	result := digit.NewResource("acct:"+user.Username+"@"+uri.Hostname(service.host)).
		Alias(service.host+"/@"+user.Username).
		Alias(service.host+"/@"+user.UserID.Hex()).
		Link(digit.RelationTypeSelf, model.MimeTypeActivityPub, user.ActivityPubURL()).
		Link(digit.RelationTypeHub, model.MimeTypeJSONFeed, user.JSONFeedURL()).
		Link(digit.RelationTypeProfile, model.MimeTypeHTML, user.ActivityPubURL()).
		Link(digit.RelationTypeAvatar, model.MimeTypeImage, user.ActivityPubIconURL()).
		Link(digit.RelationTypeSubscribeRequest, "", service.RemoteFollowURL()).
		Link(digit.RelationTypeOpenIDIssuer, "", service.host).
		Link(camper.IntentTypeAnnounce, "", service.AnnounceIntentURL()).
		Link(camper.IntentTypeCreate, "", service.CreateIntentURL()).
		Link(camper.IntentTypeDislike, "", service.DislikeIntentURL()).
		Link(camper.IntentTypeFollow, "", service.FollowIntentURL()).
		Link(camper.IntentTypeLike, "", service.LikeIntentURL())

	return result, nil
}

// AnnounceIntentURL returns the URL template for this server's "announce" Activity Intent endpoint
func (service *User) AnnounceIntentURL() string {
	return service.host + "/@me/intent/announce?object={object}&on-success={on-success}&on-cancel={on-cancel}"
}

// RemoteFollowURL returns the URL template for this server's remote-follow ("subscribe request") endpoint
func (service *User) RemoteFollowURL() string {
	return service.host + "/@me/settings/following-edit?url={uri}"
}

// CreateIntentURL returns the URL template for this server's "create" Activity Intent endpoint
func (service *User) CreateIntentURL() string {
	return service.host + "/@me/intent/create?type={type}&name={name}&summary={summary}&content={content}&inReplyTo={inReplyTo}&on-success={on-success}&on-cancel={on-cancel}"
}

// DislikeIntentURL returns the URL template for this server's "dislike" Activity Intent endpoint
func (service *User) DislikeIntentURL() string {
	return service.host + "/@me/intent/dislike?object={object}&on-success={on-success}&on-cancel={on-cancel}"
}

// FollowIntentURL returns the URL template for this server's "follow" Activity Intent endpoint
func (service *User) FollowIntentURL() string {
	return service.host + "/@me/intent/follow?object={object}&on-success={on-success}&on-cancel={on-cancel}"
}

// LikeIntentURL returns the URL template for this server's "like" Activity Intent endpoint
func (service *User) LikeIntentURL() string {
	return service.host + "/@me/intent/like?object={object}&on-success={on-success}&on-cancel={on-cancel}"
}

// CalculateTags scans the Template-defined TagPaths on this User for #hashtags,
// then writes the normalized tag names back onto the User record.
func (service *User) CalculateTags(session data.Session, user *model.User) {

	const location = "service.User.CalculateTags"

	// Load the Template (to get TagPaths)
	template, err := service.templateService.Load(user.OutboxTemplate)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Loading template", user.OutboxTemplate))
		return
	}

	// Prepare to scan all TagPaths for #hashtags
	schema := service.Schema()
	hashtags := sliceof.NewString()

	for _, path := range template.TagPaths {

		if value, err := schema.Get(user, path); err == nil {

			// Massage the value into a cleanly searchable string
			stringValue := convert.String(value)
			stringValue = html.ToSearchText(stringValue)
			hashtags = append(hashtags, parse.Hashtags(stringValue)...)
		}
	}

	// Look up normalized hashtag names in the database
	hashtagNames, _, err := service.searchTagService.NormalizeTags(session, hashtags...)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Normalizing tags", hashtags))
	}

	// Apply the normalized hashtag names to the user object
	user.Hashtags = hashtagNames
}

// RefreshTagURL copies the tag URL from the User's outbox Template onto the User, and returns TRUE
// if it changed. User.Save does the same, so a TRUE result means the User needs saving.
func (service *User) RefreshTagURL(user *model.User) bool {

	const location = "service.User.RefreshTagURL"

	// Load the Template (to get TagURL)
	template, err := service.templateService.Load(user.OutboxTemplate)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Loading template", user.OutboxTemplate))
		return false
	}

	// RULE: Nothing changes when the User already matches its Template
	if user.TagURL == template.TagURL {
		return false
	}

	user.TagURL = template.TagURL
	return true
}

/******************************************
 * SearchResulter Interface
 ******************************************/

// SearchResult returns the search index entry for the provided User: a live record for a
// searchable User, or a delete marker for everyone else.
func (service *User) SearchResult(user *model.User) model.SearchResult {

	result := model.NewSearchResult()
	result.URL = user.ProfileURL
	result.Local = true
	result.SourceDomain = service.hostname
	result.ObjectID = user.UserID
	result.OwnerID = user.UserID

	// RULE: Only a public User who allows indexing is searchable
	if !user.IsSearchable() {
		result.DeleteDate = time.Now().Unix()
		return result
	}

	result.Type = "Person"
	result.Name = user.DisplayName
	result.AttributedTo = "@" + user.Username
	result.Summary = user.StatusMessage
	result.IconURL = user.ActivityPubIconURL()
	result.Tags = user.Hashtags
	result.Text = user.DisplayName + " " + user.Username + " " + strings.Join(user.Hashtags, " ")

	return result
}

// ExistingIDs returns the provided IDs that name a User on this Domain
func (service *User) ExistingIDs(session data.Session, userIDs []primitive.ObjectID) ([]primitive.ObjectID, error) {

	const location = "service.User.ExistingIDs"

	// RULE: An empty list would match every User
	if len(userIDs) == 0 {
		return make([]primitive.ObjectID, 0), nil
	}

	result := make([]model.IDOnly, 0, len(userIDs))

	if err := service.collection(session).Query(&result, notDeleted(exp.In("_id", userIDs)), option.Fields("_id")); err != nil {
		return nil, derp.Wrap(err, location, "Querying Users by ID")
	}

	return model.GetIDOnly(result), nil
}
