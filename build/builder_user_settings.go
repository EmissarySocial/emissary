package build

import (
	"bytes"
	"html/template"
	"net/http"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	builder "github.com/benpate/exp-builder"
	"github.com/benpate/form"
	"github.com/benpate/redact"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Settings is a builder for the @user/inbox page
type Settings struct {
	_user *model.User
	CommonWithTemplate
}

// NewSettings returns a fully initialized `Settings` builder
func NewSettings(factory Factory, session data.Session, request *http.Request, response http.ResponseWriter, user *model.User, actionID string) (Settings, error) {

	const location = "build.NewSettings"

	// Load the Template
	templateService := factory.Template()
	template, err := templateService.Load("user-settings")

	if err != nil {
		return Settings{}, derp.Wrap(err, location, "Loading template")
	}

	// Create the underlying Common builder
	common, err := NewCommonWithTemplate(factory, session, request, response, template, user, actionID)

	if err != nil {
		return Settings{}, derp.Wrap(err, location, "Creating common builder")
	}

	return Settings{
		_user:              user,
		CommonWithTemplate: common,
	}, nil
}

/******************************************
 * Renderer Interface
 ******************************************/

// Render generates the string value for this Settings
func (w Settings) Render() (template.HTML, error) {

	var buffer bytes.Buffer

	// Execute step (write HTML to buffer, update context)
	status := Pipeline(w._action.Steps).Get(w._factory, &w, &buffer)

	if status.Error != nil {
		return "", derp.Wrap(status.Error, "build.Settings.Render", "Generating HTML", redact.URL(w._request.URL))
	}

	// Success!
	status.Apply(w._response)
	return template.HTML(buffer.String()), nil // #nosec G203 -- buffer holds the action pipeline's own rendered output, already escaped by html/template
}

// View executes a separate view for this Settings
func (w Settings) View(actionID string) (template.HTML, error) {

	builder, err := NewSettings(w._factory, w._session, w._request, w._response, w._user, actionID)

	if err != nil {
		return template.HTML(""), derp.Wrap(err, "build.Settings.View", "Creating Settings builder")
	}

	return builder.Render()
}

// OutboxView renders an action from the user's own outbox template, such as a Profile tab.
// A failure is reported, and renders a short notice instead of failing the whole page.
func (w Settings) OutboxView(actionID string) template.HTML {

	const location = "build.Settings.OutboxView"

	builder, err := NewOutbox(w._factory, w._session, w._request, w._response, w._user, actionID)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Creating Outbox builder", w._user.OutboxTemplate, actionID))
		return outboxViewUnavailable
	}

	result, err := builder.Render()

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Rendering Outbox action", w._user.OutboxTemplate, actionID))
		return outboxViewUnavailable
	}

	return result
}

// outboxViewUnavailable is what OutboxView renders when the user's outbox cannot render the action
const outboxViewUnavailable = template.HTML(`<div class="card border padding transition-main-card"><div class="alert-gray">Profile settings are not available for this profile template.</div></div>`)

// NavigationID returns the ID to use for highlighing navigation menus
func (w Settings) NavigationID() string {
	return "settings"
}

// PageTitle returns the human-friendly title to display at the top of the page. Implements the Builder interface.
func (w Settings) PageTitle() string {
	return "Settings"
}

// BasePath returns the URL path of this object, without any action. Implements the Builder interface.
func (w Settings) BasePath() string {
	return "/@me/settings"
}

// Permalink returns the permanent URL of the record being built. Implements the Builder interface.
func (w Settings) Permalink() string {
	return w.Host() + "/@me/settings"
}

// Token returns the URL token of the record being built. Implements the Builder interface.
func (w Settings) Token() string {
	return "users"
}

// object returns the model object being built. Implements the Builder interface.
func (w Settings) object() data.Object {
	return w._user
}

// objectID returns the unique ID of the object being built. Implements the Builder interface.
func (w Settings) objectID() primitive.ObjectID {
	return w._user.UserID
}

// objectType returns the name of the model type being built. Implements the Builder interface.
func (w Settings) objectType() string {
	return "User"
}

// schema returns the rosetta schema that validates this object. Implements the Builder interface.
func (w Settings) schema() schema.Schema {
	return schema.New(model.UserSchema())
}

// service returns the ModelService that backs this Builder. Implements the Builder interface.
func (w Settings) service() service.ModelService {
	return w._factory.User()
}

// templateRole returns the role this Template plays, which chooses the child template. Implements the Builder interface.
func (w Settings) templateRole() string {
	return "inbox"
}

// clone returns a copy of this Builder, pointed at a different action. Implements the Builder interface.
func (w Settings) clone(action string) (Builder, error) {
	return NewSettings(w._factory, w._session, w._request, w._response, w._user, action)
}

/******************************************
 * Data Accessors
 ******************************************/

// UserID returns the unique ID of the User whose settings are being built, as a string
func (w Settings) UserID() string {
	return w._user.UserID.Hex()
}

// IsMyself returns TRUE if the current user is viewing their own profile
func (w Settings) IsMyself() bool {
	return w._authorization.UserID == w._user.UserID
}

// Username returns the username of the Settings being built
func (w Settings) Username() string {
	return w._user.Username
}

// HasPassword returns TRUE if the User whose settings are being built has set a password
func (w Settings) HasPassword() bool {
	return w._user.Password != ""
}

// FollowerCount returns the follower count of the Settings being built
func (w Settings) FollowerCount() int {
	return w._user.FollowerCount
}

// FollowingCount returns the following count of the Settings being built
func (w Settings) FollowingCount() int {
	return w._user.FollowingCount
}

// RuleCount returns the rule count of the Settings being built
func (w Settings) RuleCount() int {
	return w._user.RuleCount
}

// DisplayName returns the display name of the Settings being built
func (w Settings) DisplayName() string {
	return w._user.DisplayName
}

// UserIsPublic returns TRUE if the profile of the User whose Settings page is being built is public.
// A hidden profile cannot follow people, and its templates say so instead (BUG-159).
func (w Settings) UserIsPublic() bool {
	return w._user.IsPublic
}

// ProfileURL returns the profile URL of the Settings being built
func (w Settings) ProfileURL() string {
	return w._user.ProfileURL
}

// IconURL returns the icon URL of the Settings being built
func (w Settings) IconURL() string {
	return w._user.ActivityPubIconURL()
}

/******************************************
 * Settings Methods
 ******************************************/

// Stream returns a stream object - if it is owned by the current user
func (w Settings) Stream(token string) (model.Stream, error) {

	// Load the stream from the database
	streamService := w._factory.Stream()
	stream := model.NewStream()

	if err := streamService.LoadByToken(w._session, token, &stream); err != nil {
		return model.Stream{}, derp.Wrap(err, "build.Settings.Stream", "Loading stream", token)
	}

	// RULE: Stream must be owned by the current user
	if stream.AttributedTo.UserID != w._user.UserID {
		return model.Stream{}, derp.Unauthorized("build.Settings.Stream", "You do not have permission to view this stream")
	}

	// uWu
	return stream, nil
}

// Template returns the named Template object
func (w Settings) Template(templateID string) (model.Template, error) {
	templateService := w._factory.Template()
	return templateService.Load(templateID)
}

// Circles returns a QueryBuilder for Circles owned by the current user
func (w Settings) Circles() QueryBuilder[model.Circle] {

	// Define inbound parameters
	expressionBuilder := builder.NewBuilder().
		String("label")

	// Calculate criteria
	criteria := exp.And(
		expressionBuilder.Evaluate(w._request.URL.Query()),
		exp.Equal("userId", w.AuthenticatedID()),
	)

	// Return the query builder
	return NewQueryBuilder[model.Circle](w._factory.Circle(), w._session, criteria)
}

// Followers returns a QueryBuilder that lists the signed-in User's Followers
func (w Settings) Followers() QueryBuilder[model.FollowerSummary] {

	// Define inbound parameters
	expressionBuilder := builder.NewBuilder().
		String("search", builder.WithAlias("actor.name"), builder.WithDefaultOpContains()).
		String("name", builder.WithAlias("actor.name"))

	// Calculate criteria
	criteria := exp.And(
		expressionBuilder.Evaluate(w._request.URL.Query()),
		exp.Equal("parentId", w.AuthenticatedID()),
	)

	// Return the query builder
	return NewQueryBuilder[model.FollowerSummary](w._factory.Follower(), w._session, criteria)
}

// Following returns a QueryBuilder that lists the actors the signed-in User follows
func (w Settings) Following() QueryBuilder[model.FollowingSummary] {

	expressionBuilder := builder.NewBuilder().
		String("search", builder.WithAlias("label"), builder.WithDefaultOpContains()).
		String("label")

	criteria := exp.And(
		expressionBuilder.Evaluate(w._request.URL.Query()),
		exp.Equal("userId", w.AuthenticatedID()),
	)

	return NewQueryBuilder[model.FollowingSummary](w._factory.Following(), w._session, criteria)
}

// FollowingByFolder returns every Following that the signed-in User routes into the named Folder
func (w Settings) FollowingByFolder(token string) ([]model.FollowingSummary, error) {

	// Get the UserID from the authentication scope
	userID := w.AuthenticatedID()

	if userID.IsZero() {
		return nil, derp.Unauthorized("build.Settings.FollowingByFolder", "Must be signed in to view following")
	}

	// Get the folderID from the token
	folderID, err := primitive.ObjectIDFromHex(token)

	if err != nil {
		return nil, derp.Wrap(err, "build.Settings.FollowingByFolder", "Invalid folder ID", token)
	}

	// Try to load the matching records
	followingService := w._factory.Following()
	return followingService.QueryByFolder(w._session, userID, folderID)
}

// FollowingByToken returns the signed-in User's Following record with the provided token
func (w Settings) FollowingByToken(followingToken string) (model.Following, error) {

	userID := w.AuthenticatedID()

	followingService := w._factory.Following()

	following := model.NewFollowing()

	if err := followingService.LoadByToken(w._session, userID, followingToken, &following); err != nil {
		return model.Following{}, derp.Wrap(err, "build.Settings.FollowingByToken", "Loading following")
	}

	return following, nil
}

// OAuthClients returns all OAuthClients for the current user
func (w Settings) OAuthClients() (sliceof.Object[model.OAuthClient], error) {
	userID := w.AuthenticatedID()
	oauthClientService := w._factory.OAuthClient()
	return oauthClientService.QueryByUserID(w._session, userID)
}

// OAuthUserTokens returns all OAuthUserTokens for the current user
func (w Settings) OAuthUserTokens() (sliceof.MapOfAny, error) {
	userID := w.AuthenticatedID()
	return queries.OAuthUserTokens(w._session, userID)
}

// KeyPackages returns all KeyPackages for the current user
func (w Settings) KeyPackages() (sliceof.Object[model.KeyPackage], error) {
	userID := w.AuthenticatedID()
	return w._factory.KeyPackage().QueryByUser(w._session, userID)
}

// OAuthUserTokensForExports returns all OAuthUserTokens for the current user that have the ActivityPubPortability scope
func (w Settings) OAuthUserTokensForExports() (sliceof.MapOfAny, error) {
	userID := w.AuthenticatedID()
	result, err := queries.OAuthUserTokens(w._session, userID)

	if err != nil {
		return nil, derp.Wrap(err, "build.Settings.OAuthUserTokensForExports", "Loading OAuth user tokens")
	}

	result = result.Filter(func(m mapof.Any) bool {
		var scopes sliceof.String = m.GetSliceOfString("scopes")
		return scopes.Contains(model.OAuthUserTokenScopeActivityPubPortability)
	})

	return result, nil
}

// Rules returns a QueryBuilder for Rules owned by the current user
func (w Settings) Rules() QueryBuilder[model.Rule] {
	return w.rulesQuery(exp.Equal("userId", w.AuthenticatedID()))
}

// RulesWithServerWide returns a read-only QueryBuilder for the current user's Rules and the server-wide Rules
func (w Settings) RulesWithServerWide() QueryBuilder[model.Rule] {
	return w.rulesQuery(exp.In("userId", []primitive.ObjectID{w.AuthenticatedID(), primitive.NilObjectID}))
}

// rulesQuery returns a QueryBuilder for the Rules that match the owners criteria and the search in the URL
func (w Settings) rulesQuery(owners exp.Expression) QueryBuilder[model.Rule] {

	expressionBuilder := builder.NewBuilder().
		String("search", builder.WithAlias("trigger"), builder.WithDefaultOpContains()).
		String("trigger")

	criteria := exp.And(
		expressionBuilder.Evaluate(w._request.URL.Query()),
		owners,
	)

	return NewQueryBuilder[model.Rule](w._factory.Rule(), w._session, criteria)
}

// ServerWideRule returns the server-wide Rule with the specified token, or a new Rule if there is none
func (w Settings) ServerWideRule(token string) model.Rule {

	rule := model.NewRule()

	ruleID, err := primitive.ObjectIDFromHex(token)

	if err != nil {
		return rule
	}

	if err := w._factory.Rule().LoadServerWideByID(w._session, ruleID, &rule); err != nil {
		if !derp.IsNotFound(err) {
			derp.Report(derp.Wrap(err, "build.Settings.ServerWideRule", "Loading server-wide Rule", token))
		}
		return model.NewRule()
	}

	return rule
}

// RuleByToken returns the Rule with the specified token
func (w Settings) RuleByToken(token string) model.Rule {
	ruleService := w._factory.Rule()
	rule := model.NewRule()

	if err := ruleService.LoadByToken(w._session, w.AuthenticatedID(), token, &rule); err != nil {
		derp.Report(derp.Wrap(err, "build.Settings.RuleByToken", "Loading rule", token))
	}

	return rule
}

// Imports returns all Imports for the current user
func (w Settings) Imports() (sliceof.Object[model.Import], error) {
	importService := w._factory.Import()
	return importService.QueryByUser(w._session, w.AuthenticatedID())
}

// ImportPlan generates an import plan for a given actor.
func (w Settings) ImportPlan(actor streams.Document) sliceof.Object[form.LookupCode] {
	return w.factory().Import().CalcImportPlan(actor)
}

// ImportErrors returns all errored ImportItems for this Import
func (w Settings) ImportErrors(importID primitive.ObjectID) (sliceof.Object[model.ImportItem], error) {
	return w.factory().ImportItem().RangeErrorsByImportID(w._session, w.AuthenticatedID(), importID)
}

// Privileges returns a QueryBuilder for Privileges owned by the current user
func (w Settings) Privileges() QueryBuilder[model.Privilege] {

	expressionBuilder := builder.NewBuilder().
		String("search", builder.WithAlias("emailAddress"), builder.WithDefaultOpBeginsWith())

	criteria := exp.And(
		expressionBuilder.Evaluate(w._request.URL.Query()),
		exp.Equal("userId", w._user.UserID),
	)

	return NewQueryBuilder[model.Privilege](w._factory.Privilege(), w._session, criteria)
}

// MerchantAccounts returns a QueryBuilder for MerchantAccounts owned by the current user
func (w Settings) MerchantAccounts() QueryBuilder[model.MerchantAccount] {

	expressionBuilder := builder.NewBuilder().
		String("search", builder.WithAlias("name"), builder.WithDefaultOpBeginsWith())

	criteria := exp.And(
		expressionBuilder.Evaluate(w._request.URL.Query()),
		exp.Equal("userId", w._user.UserID),
	)

	return NewQueryBuilder[model.MerchantAccount](w._factory.MerchantAccount(), w._session, criteria)
}

// ConnectedMerchantAccounts returns a QueryBuilder for the current user's MerchantAccounts that have finished onboarding
func (w Settings) ConnectedMerchantAccounts() QueryBuilder[model.MerchantAccount] {

	criteria := exp.Equal("userId", w._user.UserID).
		AndNotEqual("stateId", model.MerchantAccountStatePending)

	return NewQueryBuilder[model.MerchantAccount](w._factory.MerchantAccount(), w._session, criteria)
}

// MerchantAccount returns the MerchantAccount with the provided ID
func (w Settings) MerchantAccount(merchantAccountID string) (model.MerchantAccount, error) {
	result := model.NewMerchantAccount()
	err := w._factory.MerchantAccount().LoadByUserAndToken(w._session, w._user.UserID, merchantAccountID, &result)
	return result, err
}

// RemoteProducts syncs the remote products from all MerchantAccounts and returns the full Product catalog.
func (w Settings) RemoteProducts() (sliceof.Object[model.Product], error) {

	_, remoteProducts, err := w._factory.Product().SyncRemoteProducts(w._session, w._user.UserID)

	if err != nil {
		return nil, derp.Wrap(err, "build.Settings.RemoteProducts", "Loading products for user", w._user.UserID)
	}

	return remoteProducts, nil
}

/******************************************
 * User Connections
 ******************************************/

// UserConnections returns every external service that this User has connected
func (w Settings) UserConnections() (sliceof.Object[model.UserConnection], error) {

	result, err := w._factory.UserConnection().QueryByUser(w._session, w._user.UserID)

	if err != nil {
		return nil, derp.Wrap(err, "build.Settings.UserConnections", "Loading connections for User", w._user.UserID)
	}

	return result, nil
}

// UserConnection returns this User's connection to the named service, or an empty
// record when they have not connected it
func (w Settings) UserConnection(connectionType string) model.UserConnection {

	result := model.NewUserConnection()
	result.UserID = w._user.UserID
	result.Type = connectionType

	// A miss is the ordinary case for a service the User has never set up, so it reads as
	// an empty record rather than as an error the settings page has to render.
	if err := w._factory.UserConnection().LoadByUserAndType(w._session, w._user.UserID, connectionType, &result); err != nil {
		if !derp.IsNotFound(err) {
			derp.Report(derp.Wrap(err, "build.Settings.UserConnection", "Loading connection", connectionType))
		}
	}

	return result
}

// FollowingFilter returns the Following record that is being used to filter the Settings
func (w Settings) FollowingFilter() model.Following {

	result := model.NewFollowing()

	if !w.IsAuthenticated() {
		return result
	}

	token := w._request.URL.Query().Get("origin.followingId")

	if followingID, err := primitive.ObjectIDFromHex(token); err == nil {
		followingService := w._factory.Following()

		if err := followingService.LoadByID(w._session, w.AuthenticatedID(), followingID, &result); err == nil {
			return result
		}
	}

	return result
}

// SubBuilder creates a new builder for a child object.  This function works
// with Rule, Folder, Follower, Following, and Stream objects.  It will return
// an error if the object is not one of those types.
func (w Settings) SubBuilder(object any) (Builder, error) {

	var result Builder
	var err error

	switch typed := object.(type) {

	case model.Rule:
		result, err = NewModel(w._factory, w._session, w._request, w._response, w._template, &typed, w._actionID)

	case model.Folder:
		result, err = NewModel(w._factory, w._session, w._request, w._response, w._template, &typed, w._actionID)

	case model.Follower:
		result, err = NewFollower(w._factory, w._session, w._request, w._response, w._template, &typed, w._actionID)

	case model.Following:
		result, err = NewModel(w._factory, w._session, w._request, w._response, w._template, &typed, w._actionID)

	case model.Stream:
		result, err = NewStream(w._factory, w._session, w._request, w._response, w._template, &typed, w._actionID)

	default:
		result, err = nil, derp.Internal("build.Settings.SubBuilder", "Invalid object type", object)
	}

	if err != nil {
		err = derp.Wrap(err, "build.Settings.SubBuilder", "Creating sub-builder for object", object)
		derp.Report(err)
	}

	return result, err
}

// FollowingByURL returns the Following record for the provided URL
func (w Settings) FollowingByURL(url string) model.Following {

	// Get following service and new following record
	followingService := w._factory.Following()
	following := model.NewFollowing()

	// Null check
	if w._user == nil {
		return following
	}

	// Retrieve following record. Discard errors
	// nolint:errcheck
	_ = followingService.LoadByURL(w._session, w._user.UserID, url, &following)

	// Return the (possibly empty) Following record
	return following
}

// RuleByTrigger returns a rule that matches the current user, rule type, and trigger.
// If no rule is found, then an empty rule is returned.
func (w Settings) RuleByTrigger(ruleType string, trigger string) model.Rule {

	// Get following service and new following record
	ruleService := w._factory.Rule()
	rule := model.NewRule()

	// Null check
	if w._user == nil {
		return rule
	}

	// Retrieve rule record.  "Not Found" is acceptable, but "legitimate" errors are not.
	// In either case, do not halt the request
	if err := ruleService.LoadByMatchKey(w._session, w._user.UserID, ruleType, trigger, &rule); err != nil {
		if !derp.IsNotFound(err) {
			derp.Report(derp.Wrap(err, "build.Settings.RuleByTrigger", "Loading rule", ruleType, trigger))
		}
	}

	// Return the (possibly empty) Rule record
	return rule
}

// debug is a required part of the Builder interface
func (w Settings) debug() {
	log.Debug().Interface("object", w.object()).Msg("builder_Settings")
}

/******************************************
 * Onboarding
 ******************************************/

// OnboardingInterests returns the interests that the welcome page offers
func (w Settings) OnboardingInterests() []model.SearchTag {

	result, err := w._factory.Onboarding().Interests(w._session)

	if err != nil {
		derp.Report(derp.Wrap(err, "build.Settings.OnboardingInterests", "Loading interests"))
	}

	return result
}

// OnboardingFollowedInterests returns the normalized values of the interests this User follows
func (w Settings) OnboardingFollowedInterests() sliceof.String {

	result, err := w._factory.Onboarding().FollowedInterests(w._session, w._user.UserID)

	if err != nil {
		derp.Report(derp.Wrap(err, "build.Settings.OnboardingFollowedInterests", "Loading followed interests", w._user.UserID))
	}

	return result
}

// OnboardingCollections returns the collections that match this User's interests
func (w Settings) OnboardingCollections() []model.StarterPack {

	result, err := w._factory.Onboarding().Collections(w._session, w._user.UserID)

	if err != nil {
		derp.Report(derp.Wrap(err, "build.Settings.OnboardingCollections", "Loading collections", w._user.UserID))
	}

	return result
}
