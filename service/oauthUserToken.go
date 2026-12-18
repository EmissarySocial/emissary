package service

import (
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/slice"
	"github.com/benpate/rosetta/sliceof"
	"github.com/golang-jwt/jwt/v5"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// OAuthUserToken manages all interactions with the OAuthUserToken collection
type OAuthUserToken struct {
	oauthClientService *OAuthClient
	jwtService         *JWT
	host               string
}

// NewOAuthUserToken returns a fully populated OAuthUserToken service.
func NewOAuthUserToken() OAuthUserToken {
	return OAuthUserToken{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *OAuthUserToken) Refresh(factory *Factory) {
	service.oauthClientService = factory.OAuthClient()
	service.jwtService = factory.JWT()
	service.host = factory.Host()
}

// Close stops any background processes controlled by this service
func (service *OAuthUserToken) Close() {

}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the OAuthUserToken collection for the provided database session
func (service *OAuthUserToken) collection(session data.Session) data.Collection {
	return session.Collection("OAuthUserToken")
}

// Count returns the number of records that match the provided criteria
func (service *OAuthUserToken) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// Query returns an slice containing all of the OAuthUserTokens that match the provided criteria
func (service *OAuthUserToken) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.OAuthUserToken, error) {
	result := make([]model.OAuthUserToken, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// Iterator returns an iterator containing all of the OAuthUserTokens that match the provided criteria
func (service *OAuthUserToken) Iterator(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {
	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// Load retrieves an OAuthUserToken from the database
func (service *OAuthUserToken) Load(session data.Session, criteria exp.Expression, application *model.OAuthUserToken) error {

	if err := service.collection(session).Load(notDeleted(criteria), application); err != nil {
		return derp.Wrap(err, "service.OAuthUserToken", "Loading OAuthUserToken", criteria)
	}

	return nil
}

// Save adds/updates an OAuthUserToken in the database
func (service *OAuthUserToken) Save(session data.Session, application *model.OAuthUserToken, note string) error {

	const location = "service.OAuthUserToken.Save"

	// Validate the value (using the global application schema) before saving.  Errors name the
	// grant's ID, never the grant, whose Data holds its PKCE challenge.
	if err := service.Schema().Validate(application); err != nil {
		return derp.Wrap(err, location, "Validating OAuthUserToken using OAuthUserTokenSchema", application.OAuthUserTokenID)
	}

	// Try to save the OAuthUserToken to the database
	if err := service.collection(session).Save(application, note); err != nil {
		return derp.Wrap(err, location, "Saving OAuthUserToken", application.OAuthUserTokenID, note)
	}

	return nil
}

// Delete removes an OAuthUserToken from the database (virtual delete)
func (service *OAuthUserToken) Delete(session data.Session, application *model.OAuthUserToken, note string) error {

	// Delete this OAuthUserToken
	if err := service.collection(session).Delete(application, note); err != nil {
		return derp.Wrap(err, "service.OAuthUserToken.Delete", "Deleting OAuthUserToken", application.OAuthUserTokenID, note)
	}

	// Bueno!!
	return nil
}

// DeleteMany removes all child streams from the provided stream (virtual delete)
func (service *OAuthUserToken) DeleteMany(session data.Session, criteria exp.Expression, note string) error {

	const location = "service.OAuthUserToken.DeleteMany"

	// Get an iterator of all OAuthUserTokens that match the criteria
	it, err := service.Iterator(session, criteria)

	if err != nil {
		return derp.Wrap(err, location, "Listing streams to delete", criteria)
	}

	// Loop over each OAuthUserToken and delete it
	for userToken := model.NewOAuthUserToken(); it.Next(&userToken); userToken = model.NewOAuthUserToken() {
		if err := service.Delete(session, &userToken, note); err != nil {
			return derp.Wrap(err, location, "Deleting OAuthUserToken", userToken.OAuthUserTokenID)
		}
	}

	return nil
}

/******************************************
 * Model Service Methods
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *OAuthUserToken) ObjectType() string {
	return "OAuthUserToken"
}

// ObjectNew returns a fully initialized model.OAuthUserToken as a data.Object.
func (service *OAuthUserToken) ObjectNew() data.Object {
	result := model.NewOAuthUserToken()
	return &result
}

// ObjectID returns the unique ID of the provided OAuthUserToken. Implements the ModelService interface.
func (service *OAuthUserToken) ObjectID(object data.Object) primitive.ObjectID {

	if folder, ok := object.(*model.OAuthUserToken); ok {
		return folder.OAuthUserTokenID
	}

	return primitive.NilObjectID
}

// ObjectQuery returns every OAuthUserToken that matches the provided criteria. Implements the ModelService interface.
func (service *OAuthUserToken) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return service.collection(session).Query(result, notDeleted(criteria), options...)
}

// ObjectLoad retrieves a single OAuthUserToken as a data.Object. Implements the ModelService interface.
func (service *OAuthUserToken) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewOAuthUserToken()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave adds or updates a OAuthUserToken in the database. Implements the ModelService interface.
func (service *OAuthUserToken) ObjectSave(session data.Session, object data.Object, comment string) error {
	if folder, ok := object.(*model.OAuthUserToken); ok {
		return service.Save(session, folder, comment)
	}
	return derp.Internal("service.OAuthUserToken.ObjectSave", "Invalid object type", object)
}

// ObjectDelete marks a OAuthUserToken as deleted. Implements the ModelService interface.
func (service *OAuthUserToken) ObjectDelete(session data.Session, object data.Object, comment string) error {
	if folder, ok := object.(*model.OAuthUserToken); ok {
		return service.Delete(session, folder, comment)
	}
	return derp.Internal("service.OAuthUserToken.ObjectDelete", "Invalid object type", object)
}

// ObjectUserCan reports whether the provided Authorization may run an action on a OAuthUserToken. Implements the ModelService interface.
func (service *OAuthUserToken) ObjectUserCan(object data.Object, authorization model.Authorization, action string) error {
	return derp.Unauthorized("service.OAuthUserToken", "Not Authorized")
}

// Schema returns the rosetta schema that describes a OAuthUserToken
func (service *OAuthUserToken) Schema() schema.Schema {
	return schema.New(model.OAuthUserTokenSchema())
}

/******************************************
 * Custom Queries
 ******************************************/

// LoadByID retrieves an OAuthUserToken using its ID and the ID of the User who owns it
func (service *OAuthUserToken) LoadByID(session data.Session, userID primitive.ObjectID, oauthUserTokenID primitive.ObjectID, result *model.OAuthUserToken) error {

	criteria := exp.Equal("userId", userID).
		AndEqual("_id", oauthUserTokenID)

	return service.Load(session, criteria, result)
}

// LoadByUserAndScope loads an OAuthUserToken for the provided UserID that grants the provided scope
func (service *OAuthUserToken) LoadByUserAndScope(session data.Session, userID primitive.ObjectID, scope string, result *model.OAuthUserToken) error {

	// Equality on an array field matches any element, where $in would need an array
	criteria := exp.Equal("userId", userID).
		AndEqual("scopes", scope)

	return service.Load(session, criteria, result)
}

// LoadByClientAndID loads the grant with this ID for the given client, without authenticating anything.
// The caller checks the code or refresh secret, and the client's secret or PKCE verifier, before issuing a token.
func (service *OAuthUserToken) LoadByClientAndID(session data.Session, userTokenID primitive.ObjectID, clientID primitive.ObjectID, result *model.OAuthUserToken) error {

	criteria := exp.Equal("_id", userTokenID).
		AndEqual("clientId", clientID)

	return service.Load(session, criteria, result)
}

/******************************************
 * Custom Methods
 ******************************************/

// CreateFromUser issues a new OAuth token that grants the provided client access to a User's account
func (service *OAuthUserToken) CreateFromUser(session data.Session, user *model.User, clientID primitive.ObjectID, scope string) (model.OAuthUserToken, error) {

	const location = "service.OAuthUserToken.CreateFromUser"

	// Load the client from the database
	client := model.NewOAuthClient()
	if err := service.oauthClientService.LoadByClientID(session, clientID, &client); err != nil {
		return model.OAuthUserToken{}, derp.Wrap(err, location, "Loading client", clientID)
	}

	// Build a fresh grant directly. Unlike the browser implicit grant, this
	// server-initiated path (Mastodon account creation) DOES issue a refresh token,
	// so the created account's token can be renewed rather than dying at expiry.
	grant := model.NewOAuthUserToken()
	grant.ClientID = client.ClientID
	grant.UserID = user.UserID
	grant.Scopes = scopesFromString(scope, client.Scopes)
	grant.APIUser = true
	grant.CodeRedeemed = true // there is no authorization code in this path

	// RULE: Grant only scopes the client registered, the same rule a browser authorization applies
	for _, value := range grant.Scopes {
		if !client.AllowsScope(value) {
			return model.OAuthUserToken{}, derp.BadRequest(location, "Invalid scope", "provided: "+value, "allowed: "+strings.Join(client.Scopes, ","))
		}
	}

	// Mint the access + initial refresh token.
	if err := service.mintInitialTokens(&grant, time.Now()); err != nil {
		return model.OAuthUserToken{}, derp.Wrap(err, location, "Minting tokens")
	}

	if err := service.Save(session, &grant, "Create from user"); err != nil {
		return model.OAuthUserToken{}, derp.Wrap(err, location, "Saving grant")
	}

	return grant, nil
}

// scopesFromString parses a space/comma-delimited scope string, falling back to the
// client's full scope set when the request specifies none.
func scopesFromString(scope string, fallback sliceof.String) sliceof.String {

	if scopes := model.ParseOAuthScopes(scope); len(scopes) > 0 {
		return scopes
	}

	return fallback
}

// Create creates a new grant (OAuthUserToken) for the provided application and
// authorization. Every authorization mints a FRESH grant — there is no reuse of a
// prior grant (that shortcut handed back stale/expired tokens and ignored scope
// changes).
//
// For the authorization-code grant ("code"), Create only records the pending
// grant; the access and refresh tokens are minted later, at code exchange (see
// ExchangeCode). For the implicit grant ("token") — which has no exchange step —
// Create mints the access token now. The implicit grant does NOT issue a refresh
// token (RFC 6749 §4.2).
func (service *OAuthUserToken) Create(session data.Session, client model.OAuthClient, authorization model.Authorization, transaction model.OAuthAuthorizationRequest) (model.OAuthUserToken, error) {

	const location = "service.OAuthUserToken.Create"

	// Require that the user is actualy logged in
	if !authorization.IsAuthenticated() {
		return model.OAuthUserToken{}, derp.Unauthorized(location, "User is not logged in")
	}

	// Validate the request
	if err := transaction.Validate(client); err != nil {
		return model.OAuthUserToken{}, derp.Wrap(err, location, "Invalid OAuthUserTokenRequest")
	}

	// Build a fresh grant from the authorization
	result := model.NewOAuthUserToken()
	result.ClientID = client.ClientID
	result.UserID = authorization.UserID
	result.Scopes = transaction.Scopes()
	result.APIUser = true
	result.MastodonAPIClient = client.MastodonAPIClient

	// Bind the PKCE challenge (if any) so the code can only be redeemed with the
	// matching verifier. No-op when the client did not use PKCE.
	result.SetPKCEChallenge(transaction.CodeChallenge, transaction.CodeChallengeMethod)

	// Record the redirect_uri the code is issued to, so the token endpoint can require the same one
	result.SetRedirectURI(transaction.RedirectURI)

	// RULE: The implicit ("token") grant returns its access token directly from the
	// authorization endpoint, so it is minted now. The code grant defers minting to
	// ExchangeCode.
	if transaction.ResponseType == "token" {
		token, err := service.JWT(result.OAuthUserTokenID, result.UserID, strings.Join(result.Scopes, " "), result.AccessTokenLifetime())

		if err != nil {
			return model.OAuthUserToken{}, derp.Wrap(err, location, "Generating access token")
		}

		result.Token = token
		result.CodeRedeemed = true // there is no authorization code in this path
	}

	// RULE: The code grant gets a random, single-use code, and only its hash is stored
	if transaction.ResponseType == "code" {
		if err := result.InitCode(); err != nil {
			return model.OAuthUserToken{}, derp.Wrap(err, location, "Generating authorization code")
		}
	}

	// Save the grant to the database
	if err := service.Save(session, &result, "Create"); err != nil {
		return model.OAuthUserToken{}, derp.Wrap(err, location, "Saving OAuthUserToken", result.OAuthUserTokenID)
	}

	return result, nil
}

// ExchangeCode redeems an authorization code exactly once (RFC 6749 §4.1.3), and mints the grant's first
// access and refresh tokens when it issues them.  The caller has already authenticated the client.
func (service *OAuthUserToken) ExchangeCode(session data.Session, grant *model.OAuthUserToken) error {

	const location = "service.OAuthUserToken.ExchangeCode"

	// Spend the code, so that no other request can redeem it
	if err := service.RedeemCode(session, grant); err != nil {
		return derp.Wrap(err, location, "Redeeming authorization code")
	}

	// RULE: A grant with no scope only confirms who the User is, so it mints nothing (IndieAuth §5.3.3)
	if !grant.IssuesAccessToken() {
		return nil
	}

	// Mint the access token + initial refresh token for this grant.  A failure from here on is
	// the server's, so it is reported and the redemption rolls back with it.
	if err := service.mintInitialTokens(grant, time.Now()); err != nil {
		return derp.Wrap(err, location, "Minting tokens", derp.WithInternal())
	}

	// RULE: Persist the refresh hash so the refresh token can be validated later.
	if err := service.Save(session, grant, "Exchange authorization code"); err != nil {
		return derp.Wrap(err, location, "Saving grant", derp.WithInternal())
	}

	return nil
}

// RedeemCode spends an authorization code exactly once, and mints nothing (IndieAuth §5.3.2).  The
// caller has already matched the code's secret and authenticated the client.
func (service *OAuthUserToken) RedeemCode(session data.Session, grant *model.OAuthUserToken) error {

	const location = "service.OAuthUserToken.RedeemCode"

	// RULE: A grant with no code (implicit, or created for a User) has nothing to redeem, and is left alone
	if grant.CodeHash == "" {
		return derp.BadRequest(location, "Grant has no authorization code")
	}

	// RULE: A reused code revokes the grant it issued (RFC 6749 §4.1.2)
	if grant.CodeRedeemed {
		return service.revokeReusedCode(session, grant)
	}

	// RULE: An authorization code is short-lived.
	if grant.IsCodeExpired(time.Now()) {
		return derp.BadRequest(location, "Authorization code has expired")
	}

	// RULE: The database decides which request redeems the code, so two servers cannot both redeem it
	redeemed, err := queries.RedeemOAuthCode(session, grant.OAuthUserTokenID)

	if err != nil {
		return derp.Wrap(err, location, "Marking authorization code redeemed", grant.OAuthUserTokenID)
	}

	// RULE: Another request redeemed the code first, so this one is a reuse too
	if !redeemed {
		return service.revokeReusedCode(session, grant)
	}

	grant.CodeRedeemed = true

	// Mischief managed
	return nil
}

// revokeReusedCode deletes the grant behind a code that was presented twice, and returns the client error that refuses it
func (service *OAuthUserToken) revokeReusedCode(session data.Session, grant *model.OAuthUserToken) error {

	const location = "service.OAuthUserToken.revokeReusedCode"

	// The caller answers this refusal itself, so the transaction commits and the deletion sticks
	if err := service.Delete(session, grant, "Authorization code reused"); err != nil {
		return derp.Wrap(err, location, "Revoking grant", grant.OAuthUserTokenID)
	}

	return derp.BadRequest(location, "Authorization code has already been used; grant revoked")
}

// mintInitialTokens mints an access token and the INITIAL (generation-1) refresh
// token for a grant, setting the transient Token/RefreshToken and the stored refresh
// state (RefreshHash/Generation/RotatedAt). The caller is responsible for saving.
func (service *OAuthUserToken) mintInitialTokens(grant *model.OAuthUserToken, now time.Time) error {

	const location = "service.OAuthUserToken.mintInitialTokens"

	token, err := service.JWT(grant.OAuthUserTokenID, grant.UserID, strings.Join(grant.Scopes, " "), grant.AccessTokenLifetime())

	if err != nil {
		return derp.Wrap(err, location, "Generating access token")
	}

	secret, err := model.NewRefreshSecret()

	if err != nil {
		return derp.Wrap(err, location, "Generating refresh token")
	}

	grant.Token = token
	grant.InitRefresh(secret, now)
	grant.RefreshToken = model.BuildRefreshToken(grant.OAuthUserTokenID, grant.Generation, secret)

	return nil
}

// RefreshGrant rotates a grant in response to a refresh-token grant (RFC 6749 §6,
// with RFC 6819 rotation + reuse detection). It classifies the presented
// (generation, secret) and either rotates the grant forward — issuing a new
// access+refresh pair — or, on a confirmed reuse, revokes the grant. `scope`, when
// non-empty, may narrow (never widen) the granted scopes for the issued token.
func (service *OAuthUserToken) RefreshGrant(session data.Session, grant *model.OAuthUserToken, generation int, secret string, scope string) error {

	const location = "service.OAuthUserToken.RefreshGrant"

	now := time.Now()

	switch grant.ClassifyRefresh(generation, secret, now, model.OAuthRefreshGracePeriod) {

	case model.RefreshMatchReuse:
		// RULE: A confirmed superseded secret signals theft — revoke the grant.
		if err := service.Delete(session, grant, "Refresh token reuse detected"); err != nil {
			return derp.Wrap(err, location, "Revoking grant after reuse")
		}

		return derp.Forbidden(location, "Refresh token reuse detected; grant revoked")

	case model.RefreshMatchNone:
		return derp.BadRequest(location, "Invalid refresh_token")
	}

	// RULE: The requested scope may narrow, never widen, the granted scope.
	issuedScopes, err := narrowScopes(grant.Scopes, scope)

	if err != nil {
		return derp.Wrap(err, location, "Invalid scope")
	}

	// Rotate the refresh token forward (current secret becomes prior, new secret
	// becomes current, generation increments).
	newSecret, err := model.NewRefreshSecret()

	if err != nil {
		return derp.Wrap(err, location, "Generating refresh token")
	}

	// RULE: Sign the access token before saving the rotation. A failed signing then leaves the
	// client's current refresh token valid, instead of a saved secret the client never received.
	token, err := service.JWT(grant.OAuthUserTokenID, grant.UserID, strings.Join(issuedScopes, " "), grant.AccessTokenLifetime())

	if err != nil {
		return derp.Wrap(err, location, "Generating access token")
	}

	grant.RotateRefresh(newSecret, now)

	// RULE: Persist the rotation with the ORIGINAL granted scopes intact, so a later
	// refresh may still request any subset.
	if err := service.Save(session, grant, "Refresh token"); err != nil {
		return derp.Wrap(err, location, "Saving grant")
	}

	// Fill in the response pair. issuedScopes applies to THIS access token only; the
	// grant.Scopes assignment below is in memory only (the record keeps the full granted scopes).
	grant.Token = token
	grant.RefreshToken = model.BuildRefreshToken(grant.OAuthUserTokenID, grant.Generation, newSecret)
	grant.Scopes = issuedScopes

	return nil
}

// narrowScopes returns the scopes to issue for a refresh. An empty request keeps
// the full granted set; otherwise the requested scopes MUST each be a subset of
// the granted set (RFC 6749 §6 — a refresh may narrow scope but never widen it).
func narrowScopes(granted sliceof.String, requested string) (sliceof.String, error) {

	requestedScopes := model.ParseOAuthScopes(requested)

	if len(requestedScopes) == 0 {
		return granted, nil
	}

	result := sliceof.NewString()

	for _, scope := range requestedScopes {

		if !slice.Contains(granted, scope) {
			return nil, derp.BadRequest("service.OAuthUserToken.narrowScopes", "Requested scope exceeds granted scope", scope)
		}

		result = append(result, scope)
	}

	return result, nil
}

// DeleteByClient marks every OAuth token issued to the provided client as deleted
func (service *OAuthUserToken) DeleteByClient(session data.Session, clientID primitive.ObjectID, note string) error {
	criteria := exp.Equal("clientId", clientID)
	return service.DeleteMany(session, criteria, note)
}

// DeleteByUserID marks every OAuth grant that the provided User authorized as deleted
func (service *OAuthUserToken) DeleteByUserID(session data.Session, userID primitive.ObjectID, note string) error {

	if err := service.DeleteMany(session, exp.Equal("userId", userID), note); err != nil {
		return derp.Wrap(err, "service.OAuthUserToken.DeleteByUserID", "Deleting OAuthUserTokens", userID)
	}

	return nil
}

// JWT encodes an access token that carries the provided grant's ID, valid for lifetime (no expiry
// when zero)
func (service *OAuthUserToken) JWT(grantID primitive.ObjectID, userID primitive.ObjectID, scopes string, lifetime time.Duration) (string, error) {

	// RULE: Only zero means "never expires", so a sign slip can't mint a permanent token
	if lifetime < 0 {
		return "", derp.Internal("service.OAuthUserToken.JWT", "Token lifetime cannot be negative", lifetime.String())
	}

	now := time.Now()

	// Collect claims
	claims := jwt.MapClaims{
		"A":   true,                    // apiUser
		"U":   userID,                  // UserID
		"S":   scopes,                  // Scopes
		"K":   grantID,                 // OAuthUserTokenID (the grant this token was issued from)
		"sub": userID.Hex(),            // Standard subject (the user), for revalidation
		"iat": jwt.NewNumericDate(now), // Issued-at
	}

	// Most access tokens age out (RFC 6749). A Mastodon app's has no expiry, because those apps
	// never refresh and revocation works through the per-request grant check instead.
	if lifetime > 0 {
		claims["exp"] = jwt.NewNumericDate(now.Add(lifetime))
	}

	// Every token names the domain that signed it (BUG-305)
	if err := service.jwtService.Stamp(claims); err != nil {
		return "", derp.Wrap(err, "service.OAuthUserToken.JWT", "Naming this domain in the token")
	}

	// Create the token
	result := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	// Sign the token
	keyName, keyValue, err := service.signingKey(lifetime)

	if err != nil {
		return "", derp.Wrap(err, "service.OAuthUserToken.JWT", "Creating new JWT key")
	}

	result.Header["kid"] = keyName

	token, err := result.SignedString(keyValue)

	if err != nil {
		return "", derp.Wrap(err, "service.OAuthUserToken.JWT", "Signing JWT")
	}

	// Woot.
	return token, nil
}

// AppJWT encodes an access token that names an OAuth client and no User, and never expires
func (service *OAuthUserToken) AppJWT(clientID primitive.ObjectID, scopes string) (string, error) {

	const location = "service.OAuthUserToken.AppJWT"

	// RULE: A token that names no client names nobody at all
	if clientID.IsZero() {
		return "", derp.Internal(location, "ClientID is required")
	}

	// Collect claims.  There is no "U", "K", or "sub", because no User or grant stands behind this token
	claims := jwt.MapClaims{
		"A":   true,                           // apiUser
		"C":   clientID,                       // ClientID
		"S":   scopes,                         // Scopes
		"iat": jwt.NewNumericDate(time.Now()), // Issued-at
	}

	// Every token names the domain that signed it (BUG-305)
	if err := service.jwtService.Stamp(claims); err != nil {
		return "", derp.Wrap(err, location, "Naming this domain in the token")
	}

	// Sign with the permanent key, which the daily purge keeps
	keyName, keyValue, err := service.signingKey(0)

	if err != nil {
		return "", derp.Wrap(err, location, "Loading the permanent JWT key")
	}

	result := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	result.Header["kid"] = keyName

	token, err := result.SignedString(keyValue)

	if err != nil {
		return "", derp.Wrap(err, location, "Signing JWT")
	}

	// One token, no owner
	return token, nil
}

// signingKey returns the key that signs an access token: the permanent key for a token that
// never expires, because the daily purge would strand it, and today's key for any other
func (service *OAuthUserToken) signingKey(lifetime time.Duration) (string, any, error) {

	if lifetime > 0 {
		return service.jwtService.GetCurrentKey()
	}

	return service.jwtService.GetAPIKey()
}
