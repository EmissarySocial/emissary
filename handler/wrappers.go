package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/EmissarySocial/emissary/build"
	activitypub "github.com/EmissarySocial/emissary/handler/activitypub_user"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal"
	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// WithFunc0 is a function signature for a continuation function that requires only the domain Factory
type WithFunc0 func(ctx *steranko.Context, factory *service.Factory, session data.Session) error

// WithFunc1 is a function signature for a continuation function that requires the domain Factory and a single value
type WithFunc1[T any] func(ctx *steranko.Context, factory *service.Factory, session data.Session, value *T) error

// WithFunc2 is a function signature for a continuation function that requires the domain Factory and two values
type WithFunc2[T any, U any] func(ctx *steranko.Context, factory *service.Factory, session data.Session, value *T, value2 *U) error

// WithFunc3 is a function signature for a continuation function that requires the domain Factory and three values
type WithFunc3[T any, U any, V any] func(ctx *steranko.Context, factory *service.Factory, session data.Session, value *T, value2 *U, value3 *V) error

// HxRedirectHeader is the header that HTMX reads to force a client-side redirect
const HxRedirectHeader = "Hx-Redirect"

// WithActor resolves the Actor making the request and passes their ID (as a string) to the
// continuation function, REFUSING any request that carries a signature it cannot verify
func WithActor(serverFactory *server.Factory, fn WithFunc1[string]) echo.HandlerFunc {

	const location = "handler.WithActor"

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		// A signed-in User's cookie identifies them by their own ActivityPub URL
		if authorization := getAuthorization(ctx); authorization.IsAuthenticated() {
			if userID := authorization.UserID; !userID.IsZero() {
				user := model.NewUser()
				if err := factory.User().LoadByID(session, userID, &user); err == nil {
					actorID := user.ActivityPubURL()
					return fn(ctx, factory, session, &actorID)
				}
			}
		}

		// Otherwise, an HTTP Signature identifies a (possibly remote) Actor.
		actorID, err := resolveSignedActor(ctx.Request(), factory.ActivityStream().VerifySignature)

		if err != nil {
			return derp.Wrap(err, location, "Resolving Actor from JSON-LD")
		}

		return fn(ctx, factory, session, &actorID)
	})
}

// resolveSignedActor returns the ID of the Actor named by the request's HTTP Signature, or an empty
// string when the request carries no signature at all
func resolveSignedActor(request *http.Request, verifySignature func(*http.Request) (sigs.Signature, error)) (string, error) {

	const location = "handler.resolveSignedActor"

	// The three cases this function exists to keep apart are: no signature (anonymous), a valid
	// signature (an Actor), and a signature that FAILS to verify (a refusal). Collapsing the third
	// into the first is BUG-20.

	// RULE: A request that offers no Signature at all is Anonymous, not refused
	if !sigs.HasSignature(request) {
		return "", nil
	}

	signature, err := verifySignature(request)

	// RULE: A signature that is present but INVALID fails the whole request. Falling through to
	// anonymous would hand the peer a normal-looking response with no hint that their signature was
	// rejected -- their operator then hunts a permissions bug that does not exist. Nothing is logged
	// or reported: the 401 IS the signal, and it reaches the only party who can act on it. The
	// message is fixed on purpose, so verifier internals never reach an unauthenticated prober.
	if err != nil {
		return "", derp.Unauthorized(location, "Invalid HTTP Signature")
	}

	// A verified signature speaks for its Actor
	return signature.ActorID(), nil
}

// WithActorAndUser resolves both the requesting Actor (authenticated by HTTP signatures) and the
// requested (but un-authenticated) User from the URL path
func WithActorAndUser(serverFactory *server.Factory, fn WithFunc2[string, model.User]) echo.HandlerFunc {

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {
		return WithActor(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session, actorID *string) error {
			return WithUser(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {
				return fn(ctx, factory, session, actorID, user)
			})(ctx)
		})(ctx)
	})
}

// WithAuthorizedActorAndUser resolves the requesting Actor and the requested User, refusing the
// request unless that Actor is both identified and welcome
func WithAuthorizedActorAndUser(serverFactory *server.Factory, fn WithFunc2[string, model.User]) echo.HandlerFunc {

	const location = "handler.WithAuthorizedActorAndUser"

	// This is the authorized-fetch ("secure mode") gate, and it is wired to NO route today --
	// it is kept for a future Domain-level RequireSignedFetch setting. No handler may assume it
	// runs; check server.go for a route's actual wrapper. Its unit test drives the disposition
	// gate directly, so a green CI says nothing about reachability. (BUG-21)
	return WithActor(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session, actorID *string) error {

		// RULE: Anonymous requests are refused before the target is even loaded, so probing
		// reveals nothing. A capable remote server retries the 401 with a signed request.
		if *actorID == "" {
			return derp.Unauthorized(location, "Authentication required")
		}

		return WithUser(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

			// Evaluate the target User's Rules (plus admin-tier rules) against the requester
			disposition, err := factory.Rule().DispositionForKeys(session, user.UserID, model.ActorMatchKeys(*actorID), time.Now().Unix())

			// RULE: The gate fails CLOSED -- a rules-query failure must not serve a blocked actor
			if err != nil {
				return derp.Wrap(err, location, "Checking rules for authorized fetch", *actorID)
			}

			// RULE: A blocked requester is refused before the continuation runs
			if refusal := authorizedActorRefusal(location, disposition); refusal != nil {
				return refusal
			}

			// Pass the vetted Actor and User to the continuation function
			return fn(ctx, factory, session, actorID, user)
		})(ctx)
	})
}

// authorizedActorRefusal maps a requester's rule disposition to the authorized-fetch outcome
func authorizedActorRefusal(location string, disposition model.RuleDisposition) error {

	// RULE: A blocked requester gets a 404 -- identical to a User who does not exist -- so that
	// signed probing cannot tell the two apart. MUTE and bare LABEL matches deliberately do NOT
	// gate here: a muted actor must never be able to detect the mute (D5).
	if disposition.IsBlocked() {
		return derp.NotFound(location, "User not found")
	}

	// The velvet rope parts.
	return nil
}

// WithActorAndStream resolves both the requesting Actor (authenticated by HTTP signatures) and the
// Stream they have requested
func WithActorAndStream(serverFactory *server.Factory, fn WithFunc2[string, model.Stream]) echo.HandlerFunc {

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {
		return WithActor(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session, actorID *string) error {
			return WithStream(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session, stream *model.Stream) error {
				return fn(ctx, factory, session, actorID, stream)
			})(ctx)
		})(ctx)
	})
}

// WithAuthenticatedAPI handles boilerplate code for requests that require a signed-in user (but does not load the User from the database)
func WithAuthenticatedAPI(serverFactory *server.Factory, fn WithFunc0) echo.HandlerFunc {

	const location = "handler.WithAuthenticatedAPI"

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		// IF the user is NOT signed in, then stop here
		if authorization := getAuthorization(ctx); authorization.NotAuthenticated() {
			return derp.Unauthorized(location, "You must be signed in to perform this action")
		}

		// Call the continuation function
		return fn(ctx, factory, session)
	})
}

// WithAuthenticatedUser handles boilerplate code for requests that require a signed-in user
func WithAuthenticatedUser(serverFactory *server.Factory, fn WithFunc1[model.User]) echo.HandlerFunc {

	const location = "handler.WithAuthenticatedUser"

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		// Guarantee that the user is signed in
		authorization := getAuthorization(ctx)

		if !authorization.IsAuthenticated() {
			return derp.Unauthorized(location, "You must be signed in to perform this action")
		}

		// Load the User from the database
		userService := factory.User()
		user := model.NewUser()

		if err := userService.LoadByID(session, authorization.UserID, &user); err != nil {
			return derp.Wrap(err, location, "Loading User", derp.WithUnauthorized())
		}

		// If this user has moved, then they cannot access to this server anymore.
		// Send them to their new server instead.
		if user.MovedTo != "" {
			factory.Steranko(session).SignOut(ctx)
			ctx.Response().Header().Set(HxRedirectHeader, "/signout")
			return ctx.Redirect(http.StatusTemporaryRedirect, "/signout")
		}

		// Call the continuation function
		return fn(ctx, factory, session, &user)
	})
}

// WithConnection handles boilerplate code for requests that load a Connection object
func WithConnection(provider string, serverFactory *server.Factory, fn WithFunc1[model.Connection]) echo.HandlerFunc {

	const location = "handler.WithConnection"

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		// Load the Connection from the database
		connectionService := factory.Connection()
		connection := model.NewConnection()

		if provider == "" {
			provider = ctx.Param("provider")
		}

		if err := connectionService.LoadByProvider(session, provider, &connection); err != nil {
			return derp.Wrap(err, location, "Loading Connection")
		}

		// Call the continuation function
		return fn(ctx, factory, session, &connection)
	})
}

// WithDomain handles boilerplate code for requests that load a domain object
func WithDomain(serverFactory *server.Factory, fn WithFunc1[model.Domain]) echo.HandlerFunc {

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {
		readOnlyDomain := factory.Domain().Cached()
		return fn(ctx, factory, session, readOnlyDomain)
	})
}

// WithFactory handles boilerplate code for requests that require only the domain Factory, and
// treats an OAuth access token as no credential at all, so an app's token is never a web session
func WithFactory(serverFactory *server.Factory, fn WithFunc0) echo.HandlerFunc {
	return withoutAccessTokens(WithAPIFactory(serverFactory, fn))
}

// WithAPIFactory handles boilerplate code for requests that require only the domain Factory, and
// leaves an OAuth access token in the request for the wrappers that read one
func WithAPIFactory(serverFactory *server.Factory, fn WithFunc0) echo.HandlerFunc {

	const location = "handler.WithAPIFactory"

	return func(ctx echo.Context) error {

		// Validate the domain name
		factory, err := serverFactory.ByContext(ctx)

		if err != nil {
			return derp.Wrap(err, location, "Unrecognized Domain")
		}

		/////////////////////////////////////////////////////////
		// GET, HEAD, and QUERY requests use a simple "read only" database session

		// Call the continuation function
		if isReadOnlyMethod(ctx.Request().Method) {

			// Create a Read only database session
			session, err := factory.Server().Session(ctx.Request().Context())

			if err != nil {
				return derp.Wrap(err, location, "Opening database session")
			}

			defer session.Close()

			// Publish IndieAuth discovery on every page, so the address a User types finds the endpoints
			advertiseIndieAuth(ctx.Response().Header(), factory.Host(), factory.Domain().Cached().HasPrimaryUser())

			// Create a context that wraps this echo.Context and data.Session
			sterankoContext := factory.Steranko(session).Context(ctx)

			// Execute the *actual* handler (success alleged)
			return fn(
				sterankoContext,
				factory,
				session,
			)
		}

		/////////////////////////////////////////////////////////
		// POST requests are wrapped in a MongoDB transaction

		if err := runInTransaction(ctx, factory, fn); err != nil {
			return derp.Wrap(err, location, "Executing inner handler function")
		}

		// Success alleged.
		return nil
	}
}

// runInTransaction runs a handler inside a database transaction, which commits only if the handler succeeds
func runInTransaction(ctx echo.Context, factory *service.Factory, fn WithFunc0) error {

	// factory.WithTransaction (not factory.Server().WithTransaction) attaches the
	// post-commit task spool, so queue tasks publish only after the commit.
	_, err := factory.WithTransaction(ctx.Request().Context(), func(session data.Session) (any, error) {
		sterankoContext := factory.Steranko(session).Context(ctx)
		return nil, fn(sterankoContext, factory, session)
	})

	// RULE: A refused form is answered here, once its transaction has rolled back
	if inline := (build.InlineError{}); errors.As(err, &inline) {
		return inline.Write(ctx.Response())
	}

	return err
}

// MethodQuery is the HTTP QUERY method: a safe, idempotent request that carries its query in the body.
const MethodQuery = "QUERY"

// isReadOnlyMethod returns TRUE for the HTTP methods that WithFactory serves from a
// read-only database session instead of a transaction.
func isReadOnlyMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == MethodQuery
}

// WithFollowing handles boilerplate code for requests that load a Following object
func WithFollowing(serverFactory *server.Factory, fn WithFunc1[model.Following]) echo.HandlerFunc {

	const location = "handler.WithFollowing"

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		// Parse the UserID from the query string
		userID, err := primitive.ObjectIDFromHex(ctx.Param("userId"))

		if err != nil {
			return derp.Wrap(err, location, "Invalid UserID", userID)
		}

		// Parse the Following from the query string
		followingID, err := primitive.ObjectIDFromHex(ctx.Param("followingId"))

		if err != nil {
			return derp.Wrap(err, location, "Invalid FollowingID", followingID)
		}

		// Load the following record from the database
		followingService := factory.Following()
		following := model.NewFollowing()

		if err := followingService.LoadByID(session, userID, followingID, &following); err != nil {
			return derp.Wrap(err, location, "Loading following record", userID, followingID)
		}

		return fn(ctx, factory, session, &following)
	})
}

// WithIdentity handles boilerplate code for requests that load (or create) the requester's Identity
func WithIdentity(serverFactory *server.Factory, fn WithFunc1[model.Identity]) echo.HandlerFunc {

	const location = "handler.WithIdentity"

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		authorization := getAuthorization(ctx)
		identityService := factory.Identity()

		// RULE: A User session uses the Identity that User owns, whatever IdentityID its cookie
		// carries, so a cookie joined to a guest Identity before BUG-314 is ignored here
		if authorization.IsAuthenticated() {

			user := model.NewUser()

			if err := factory.User().LoadByID(session, authorization.UserID, &user); err != nil {
				return derp.Wrap(err, location, "Loading signed-in user")
			}

			identity, err := identityService.LoadOrCreateForUser(session, &user)

			if err != nil {
				return derp.Wrap(err, location, "Loading Identity for signed-in User")
			}

			return fn(ctx, factory, session, &identity)
		}

		// A visitor with no guest session signs in first
		if authorization.IdentityID.IsZero() {
			return ctx.Redirect(http.StatusSeeOther, "/@guest/signin")
		}

		// Otherwise, load the guest's Identity directly from the database
		identity := model.NewIdentity()

		if err := identityService.LoadByID(session, authorization.IdentityID, &identity); err != nil {

			// RULE: A guest whose Identity was merged away or deleted is signed out, not shown an error (BUG-314 §7b)
			if derp.IsNotFound(err) {
				factory.Steranko(session).SignOut(ctx)
				return ctx.Redirect(http.StatusSeeOther, "/@guest/signin")
			}

			return derp.Wrap(err, location, "Loading Identity")
		}

		// RULE: A guest session never holds an Identity a User owns (BUG-314 D4)
		if identity.IsOwned() {
			factory.Steranko(session).SignOut(ctx)
			return ctx.Redirect(http.StatusSeeOther, "/signin")
		}

		// Call the continuation function
		return fn(ctx, factory, session, &identity)
	})
}

// WithMerchantAccount handles boilerplate code for requests that load a MerchantAccount object
func WithMerchantAccount(serverFactory *server.Factory, fn WithFunc1[model.MerchantAccount]) echo.HandlerFunc {

	const location = "handler.WithMerchantAccount"

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		// Load the MerchantAccount from the database
		merchantAccountService := factory.MerchantAccount()
		merchantAccount := model.NewMerchantAccount()
		merchantAccountToken := ctx.QueryParam("merchantAccountId")

		if err := merchantAccountService.LoadByToken(session, merchantAccountToken, &merchantAccount); err != nil {
			return derp.Wrap(err, location, "Loading MerchantAccount")
		}

		// Call the continuation function
		return fn(ctx, factory, session, &merchantAccount)
	})
}

// WithMerchantAccountJWT handles boilerplate code for requests that name their Product inside a signed JWT
func WithMerchantAccountJWT(serverFactory *server.Factory, fn WithFunc2[model.MerchantAccount, model.Product]) echo.HandlerFunc {

	const location = "handler.WithMerchantAccountJWT"

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		// Parse the JWT token from the Request
		jwtService := factory.JWT()
		claims := jwt.MapClaims{}

		if err := jwtService.ParseToken(ctx.QueryParam("jwt"), &claims); err != nil {
			return derp.Wrap(err, location, "Parsing JWT token")
		}

		// Retrive the ProductID
		productID, isString := claims["productId"].(string)
		if !isString {
			return derp.BadRequest(location, "ProductID in JWT token must be a string")
		}

		// Retrieve TransactionID (client_reference_id)
		transactionID, isString := claims["transactionId"].(string)
		if !isString {
			return derp.BadRequest(location, "AuthorizationCode in JWT token must be a string")
		}

		// Apply the values to the context
		ctx.QueryParams().Set("productId", productID)
		ctx.QueryParams().Set("transactionId", transactionID)

		// Continue processing using WithMerchantAccount
		return WithProduct(serverFactory, fn)(ctx)
	})
}

// WithOAuthUser handles boilerplate code for requests that an OAuth client makes with an access token
// carrying the ActivityPub portability scope, loading the grant and the User the token names
func WithOAuthUser(serverFactory *server.Factory, fn WithFunc2[model.OAuthUserToken, model.User]) echo.HandlerFunc {

	const location = "handler.WithOAuthUser"

	// WithAPIFactory leaves the access token in the request, so steranko parses it as the caller's claims
	return WithAPIFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		authorization := getAuthorization(ctx)

		// RULE: The caller presents an access token with the portability scope for the User named in the URL
		if err := requireAccessToken(authorization, model.OAuthUserTokenScopeActivityPubPortability, ctx.Param("userId")); err != nil {
			return derp.Wrap(err, location, "Checking access token")
		}

		// Load the grant by ID. A missing record means the grant was revoked, so the
		// (still-signed) access token is no longer honored.
		oauthUserToken := model.NewOAuthUserToken()

		if err := factory.OAuthUserToken().LoadByID(session, authorization.UserID, authorization.OAuthUserTokenID, &oauthUserToken); err != nil {
			return derp.Wrap(err, location, "Loading OAuthUserToken", derp.WithUnauthorized())
		}

		// Load the User the token was issued for
		user := model.NewUser()

		if err := factory.User().LoadByID(session, authorization.UserID, &user); err != nil {
			return derp.Wrap(err, location, "Loading User", derp.WithUnauthorized())
		}

		// RULE: A User who has moved to another server has no account here for an app to reach
		if user.MovedTo != "" {
			return derp.Unauthorized(location, "User has moved to another server")
		}

		// Call the continuation function
		return fn(ctx, factory, session, &oauthUserToken, &user)
	})
}

// requireAccessToken reports why these claims may not use an OAuth route for the User named in the URL
func requireAccessToken(authorization model.Authorization, scope string, userID string) error {

	const location = "handler.requireAccessToken"

	// RULE: Only an OAuth access token may use this route; a cookie session is refused
	if !authorization.IsAccessToken() {
		return derp.Unauthorized(location, "An OAuth access token is required")
	}

	// RULE: The token must name the grant it was issued from, so that revoking the grant refuses it
	if authorization.OAuthUserTokenID.IsZero() {
		return derp.Unauthorized(location, "Access token is not an OAuth grant")
	}

	// RULE: The token must have been granted the scope this route requires
	if !authorization.HasScope(scope) {
		return derp.Forbidden(location, "Access token does not carry the required scope", scope)
	}

	// RULE: Can only request routes that match the token's UserID
	if userID != authorization.UserID.Hex() {
		return derp.NotFound(location, "UserID in URL must match the access token's User")
	}

	// Station
	return nil
}

// WithOwner handles boilerplate code for requests that are restricted to the domain owner
func WithOwner(serverFactory *server.Factory, fn WithFunc0) echo.HandlerFunc {

	const location = "handler.WithOwner"

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		// Guarantee that the user is signed in
		if authorization := getAuthorization(ctx); !authorization.DomainOwner {
			return derp.Unauthorized(location, "You must be the domain owner to perform this action")
		}

		// Call the continuation function
		return fn(ctx, factory, session)
	})
}

// WithPrivilege handles boilerplate code for requests that load a Privilege belonging to the requester's Identity
func WithPrivilege(serverFactory *server.Factory, fn WithFunc2[model.Identity, model.Privilege]) echo.HandlerFunc {

	const location = "handler.WithPrivilege"

	return WithIdentity(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session, identity *model.Identity) error {

		// Load the Privilege from the database
		privilegeService := factory.Privilege()
		privilege := model.NewPrivilege()

		privilegeID, err := primitive.ObjectIDFromHex(ctx.Param("privilegeId"))

		if err != nil {
			return derp.BadRequest(location, "Invalid PrivilegeID", "PrivilegeID must be a valid ObjectID")
		}

		if err := privilegeService.LoadByIdentity(session, identity.IdentityID, privilegeID, &privilege); err != nil {
			return derp.Wrap(err, location, "Loading Privilege")
		}

		// Call the continuation function
		return fn(ctx, factory, session, identity, &privilege)
	})
}

// WithProduct handles boilerplate code for requests that use a Product object
func WithProduct(serverFactory *server.Factory, fn WithFunc2[model.MerchantAccount, model.Product]) echo.HandlerFunc {

	const location = "handler.WithProduct"

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		// Load the Product from the URL parameters
		productService := factory.Product()
		product := model.NewProduct()

		if err := productService.LoadByToken(session, ctx.QueryParam("productId"), &product); err != nil {
			return derp.Wrap(err, location, "Loading Product")
		}

		// Load the MerchantAccount used for the Product
		merchantAccountService := factory.MerchantAccount()
		merchantAccount := model.NewMerchantAccount()

		if err := merchantAccountService.LoadByID(session, product.MerchantAccountID, &merchantAccount); err != nil {
			return derp.Wrap(err, location, "Loading MerchantAccount")
		}

		// Call the continuation function
		return fn(ctx, factory, session, &merchantAccount, &product)
	})
}

// WithRegistration handles boilerplate code for requests that use a Registration object
func WithRegistration(serverFactory *server.Factory, fn WithFunc2[model.Domain, model.Registration]) echo.HandlerFunc {

	const location = "handler.WithRegistration"

	return WithDomain(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session, readOnlyDomain *model.Domain) error {

		// Require that a registration form has been defined
		if !readOnlyDomain.HasRegistrationForm() {
			return ctx.NoContent(http.StatusNotFound)
		}

		// Try to load a (populated) Registration object from the factory
		registrationService := factory.Registration()
		registration, err := registrationService.Load(readOnlyDomain.RegistrationID)

		if err != nil {
			return derp.Wrap(err, location, "Loading Registration")
		}

		if registration.IsZero() {
			return ctx.NoContent(http.StatusNotFound)
		}

		// Call the continuation function
		return fn(ctx, factory, session, readOnlyDomain, &registration)
	})
}

// WithSearchQuery handles boilerplate code for requests that load a search query
func WithSearchQuery(serverFactory *server.Factory, fn WithFunc1[model.SearchQuery]) echo.HandlerFunc {

	const location = "handler.WithSearchQuery"

	// RULE: This builds on WithFactory, NOT WithTemplate/WithStream.  A SearchQuery actor has no
	// Stream, and these routes declare no ":stream" parameter for WithStream to load.  See BUG-148.
	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		searchQueryService := factory.SearchQuery()

		// If we have a valid token, then use it to  look up the search query
		if token := ctx.Param("searchId"); token != "" {
			searchQuery := model.NewSearchQuery()
			if err := searchQueryService.LoadByToken(session, token, &searchQuery); err != nil {
				return derp.Wrap(err, location, "Loading search query from database")
			}

			// Call the continuation function
			return fn(ctx, factory, session, &searchQuery)
		}

		// Otherwise, make a new token using the URL parameters provided
		searchQuery, err := searchQueryService.LoadOrCreate(session, ctx.QueryParams())

		if err != nil {
			return derp.Wrap(err, location, "Creating search query token")
		}

		// Call the continuation function
		return fn(ctx, factory, session, &searchQuery)
	})
}

// WithStream handles boilerplate code for requests that load a Stream
func WithStream(serverFactory *server.Factory, fn WithFunc1[model.Stream]) echo.HandlerFunc {

	const location = "handler.WithStream"

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		// Load the Stream from the database
		streamService := factory.Stream()
		stream := model.NewStream()
		token := getStreamToken(ctx)

		// RULE: A route that declares no ":stream" parameter is wired wrong, and has no Stream to load
		if token == "" {
			return derp.Internal(location, "Route declares no :stream parameter", ctx.Path())
		}

		// Try to load the Stream using a Token
		if err := streamService.LoadByToken(session, token, &stream); err != nil {

			// Anything but a "Not Found" error is a problem
			if !derp.IsNotFound(err) {
				return derp.Wrap(err, location, "Loading stream from database")
			}

			// RULE: A missing home page means "startup" mode only on a Domain that is still being set up
			if isStartupHome(token, factory.Domain().Cached()) {
				return ctx.Redirect(http.StatusTemporaryRedirect, "/startup")
			}

			// Maybe you want a User, but didn't type the "@" prefix?
			user := model.NewUser()
			if err := factory.User().LoadByUsername(session, token, &user); err == nil {

				// If the user has moved, then forward to the Oracle
				if user.MovedTo != "" {
					ctx.Response().Header().Set(HxRedirectHeader, user.MovedTo)
					return ctx.Redirect(http.StatusSeeOther, user.MovedTo)
				}

				// Forward to the User's page (with the correct URL)
				return ctx.Redirect(http.StatusSeeOther, "/@"+user.Username)
			}

			// I give up, man..
			return ctx.NoContent(http.StatusNotFound)
		}

		// If this Stream has been moved, then redirect to the Oracle
		if stream.MovedTo != "" {
			newURL := stream.MovedTo + "?url=" + stream.ActivityPubURL()
			ctx.Response().Header().Set(HxRedirectHeader, newURL)
			return ctx.Redirect(http.StatusPermanentRedirect, newURL)
		}

		// Otherwise, continue rendering the Stream
		return fn(ctx, factory, session, &stream)
	})
}

// WithTemplate handles boilerplate code for requests that load a Stream and its corresponding Template
func WithTemplate(serverFactory *server.Factory, fn WithFunc2[model.Template, model.Stream]) echo.HandlerFunc {

	const location = "handler.WithTemplate"

	return WithStream(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session, stream *model.Stream) error {

		// Load the Stream from the database
		template, err := factory.Template().Load(stream.TemplateID)

		if err != nil {
			return derp.Wrap(err, location, "Template is not defined", stream.TemplateID)
		}

		// Call the continuation function
		return fn(ctx, factory, session, &template, stream)
	})
}

// WithUser handles boilerplate code for requests that load a user by username or ID
func WithUser(serverFactory *server.Factory, fn WithFunc1[model.User]) echo.HandlerFunc {

	const location = "handler.WithUser"

	return WithFactory(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

		// Parse/Validate the Username/UserID
		userID, err := profileUsername(ctx)

		if err != nil {
			return derp.Wrap(err, location, "Invalid Username")
		}

		// Try to load the User from the database
		userService := factory.User()
		user := model.NewUser()
		if err := userService.LoadByToken(session, userID, &user); err != nil {
			return derp.Wrap(err, location, "Loading User")
		}

		// Handle redirects for Users who have moved away.
		if user.MovedTo != "" {
			ctx.Response().Header().Set(HxRedirectHeader, user.MovedTo)
			return ctx.Redirect(http.StatusPermanentRedirect, user.MovedTo)
		}

		// Call the continuation function
		return fn(ctx, factory, session, &user)
	})
}

// WithUserForwarding handles boilerplate code for requests that load a user by username or ID
// and, when called with a UserID/objectId, forwards to the user's correct username
func WithUserForwarding(serverFactory *server.Factory, fn WithFunc1[model.User]) echo.HandlerFunc {

	const location = "handler.WithUserForwarding"

	return WithUser(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

		// Parse/Validate the Username/UserID
		userID, err := profileUsername(ctx)

		if err != nil {
			return derp.Wrap(err, location, "Invalid Username")
		}

		// If this is a JSON-LD request, then skip the forwarding and just return the User
		if hannibal.IsActivityPubRequest(ctx.Request()) {
			return activitypub.RenderProfileJSONLD(ctx, factory, session, user)
		}

		// If the user token is already a username, then continue without interruption
		if _, err := primitive.ObjectIDFromHex(userID); err != nil {
			return fn(ctx, factory, session, user)
		}

		// If the user has some wonky username that LOOKS like a hex string, then we should just continue without forwarding
		if user.Username == userID {
			return fn(ctx, factory, session, user)
		}

		// Build the user's correct URL
		correctURL := canonicalProfileURL(user.Username, ctx.Param("action"), ctx.Request().URL.RawQuery)

		// If this is an HTMX request, then we can just update the header and continue without a full redirect
		if ctx.Request().Header.Get("Hx-Request") == "true" {
			ctx.Response().Header().Set("HX-Replace-Url", correctURL)
			return fn(ctx, factory, session, user)
		}

		// Otherwise, we can skip the remaining code and just redirect to the correctURL
		return ctx.Redirect(http.StatusSeeOther, correctURL)

	})
}

// canonicalProfileURL returns the address that a profile request made by UserID forwards to: the
// same request, addressed by username, keeping the query string that carries a page's state.
func canonicalProfileURL(username string, action string, rawQuery string) string {

	result := "/@" + username

	if action != "" {
		result += "/" + action
	}

	if rawQuery != "" {
		result += "?" + rawQuery
	}

	return result
}

// WithOAuthUserStream handles boilerplate code for requests that load both a User and a Stream,
// and validates that the Stream is a profile post of the User
func WithOAuthUserStream(serverFactory *server.Factory, fn WithFunc3[model.OAuthUserToken, model.User, model.Stream]) echo.HandlerFunc {

	const location = "handler.WithOAuthUserStream"

	return WithOAuthUser(serverFactory, func(ctx *steranko.Context, factory *service.Factory, session data.Session, oauthUserToken *model.OAuthUserToken, user *model.User) error {

		// Load the Stream from the database
		streamService := factory.Stream()
		stream := model.NewStream()
		streamID, err := primitive.ObjectIDFromHex(ctx.Param("streamId"))

		if err != nil {
			return derp.Wrap(err, location, "Invalid StreamID", ctx.Param("streamId"))
		}

		if err := streamService.LoadByID(session, streamID, &stream); err != nil {
			return derp.Wrap(err, location, "Loading Stream", streamID)
		}

		// RULE: Require that this Stream is a part of this User's profile
		if stream.ParentIDs.First() != user.UserID {
			return derp.Forbidden(location, "Stream must be owned by this User")
		}

		// Call the continuation function
		return fn(ctx, factory, session, oauthUserToken, user, &stream)
	})
}
