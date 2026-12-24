package mastodon

import (
	"net/http"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/route"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Authorizer returns a toot.Authorizer that parses the JWT in a request's "Authorization"
// header, and returns the model.Authorization it carries
func Authorizer(serverFactory *server.Factory) toot.Authorizer[model.Authorization] {

	const location = "handler.mastodon.Authorizer"

	return func(request *http.Request) (model.Authorization, error) {

		// Get the factory for this domain
		hostname := serverFactory.Hostname(request)
		factory, err := serverFactory.ByHostname(hostname)

		if err != nil {
			return model.Authorization{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Parse the JWT from the request. An expired, malformed or badly signed token is a 401, not a
		// 500: Mastodon apps only react to a 401, and any other status leaves them stuck on a dead token.
		jwtService := factory.JWT()
		token, err := jwtService.Parse(request)

		if err != nil {
			return model.Authorization{}, derp.Unauthorized(location, "Invalid bearer token", err)
		}

		// Validate the token
		if !token.Valid {
			return model.Authorization{}, derp.Unauthorized(location, "Invalid bearer token: failed validation")
		}

		authorization, ok := token.Claims.(*model.Authorization)

		if !ok {
			return model.Authorization{}, derp.Unauthorized(location, "Invalid bearer token: unrecognized claims")
		}

		// RULE: An app token names no User, so it is honored only on the one route that needs none
		if authorization.IsAppToken() {

			if err := requireApp(*authorization, request.URL.Path, clientLoader(factory)); err != nil {
				return model.Authorization{}, derp.Wrap(err, location, "Checking app token")
			}

			return *authorization, nil
		}

		// RULE: The grant behind the token must still exist, so disconnecting an app takes effect at once
		if err := requireGrant(*authorization, grantLoader(factory)); err != nil {
			return model.Authorization{}, derp.Wrap(err, location, "Checking OAuth grant")
		}

		// Return the token to the caller.
		return *authorization, nil
	}
}

// requireApp returns a 401 when an app token is used on any route but "verify app credentials", or
// its client is gone, and passes any other loading error through
func requireApp(authorization model.Authorization, path string, loadClient func(clientID primitive.ObjectID) error) error {

	const location = "handler.mastodon.requireApp"

	// RULE: Every other handler assumes a User.  Checked first, so a refusal costs no query
	if path != route.GetApplication_VerifyCredentials {
		return derp.Unauthorized(location, "An app token cannot use this route")
	}

	// RULE: Only a missing client retires its tokens; a database error must not look like a revoke
	if err := loadClient(authorization.ClientID); err != nil {

		if derp.IsNotFound(err) {
			return derp.Unauthorized(location, "OAuth client has been deleted", authorization.ClientID.Hex())
		}

		return derp.Wrap(err, location, "Loading OAuth client", authorization.ClientID.Hex())
	}

	// The app is who it says it is
	return nil
}

// clientLoader returns a function that loads one OAuth client from this domain's database
func clientLoader(factory *service.Factory) func(clientID primitive.ObjectID) error {

	const location = "handler.mastodon.clientLoader"

	return func(clientID primitive.ObjectID) error {

		session, cancel, err := factory.Session(10 * time.Second)

		if err != nil {
			return derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		client := model.NewOAuthClient()
		return factory.OAuthClient().LoadByClientID(session, clientID, &client)
	}
}

// requireGrant returns a 401 when the token carries no grant or its grant is gone (disconnected
// or revoked), and passes any other loading error through
func requireGrant(authorization model.Authorization, loadGrant func(userID primitive.ObjectID, grantID primitive.ObjectID) error) error {

	const location = "handler.mastodon.requireGrant"

	// RULE: Mastodon API tokens are always issued from an OAuth grant
	if authorization.OAuthUserTokenID.IsZero() {
		return derp.Unauthorized(location, "Bearer token is not an OAuth grant")
	}

	// RULE: Every handler past this point acts for a User, and a zero UserID would save server-wide records
	if authorization.UserID.IsZero() {
		return derp.Unauthorized(location, "Bearer token names no User")
	}

	// RULE: Only a missing grant signs the app out; a database error must not look like a revoke
	if err := loadGrant(authorization.UserID, authorization.OAuthUserTokenID); err != nil {

		if derp.IsNotFound(err) {
			return derp.Unauthorized(location, "OAuth grant has been revoked", authorization.OAuthUserTokenID.Hex())
		}

		return derp.Wrap(err, location, "Loading OAuth grant", authorization.OAuthUserTokenID.Hex())
	}

	// Still connected. Carry on.
	return nil
}

// grantLoader returns a function that loads one User's OAuth grant from this domain's database
func grantLoader(factory *service.Factory) func(userID primitive.ObjectID, grantID primitive.ObjectID) error {

	const location = "handler.mastodon.grantLoader"

	return func(userID primitive.ObjectID, grantID primitive.ObjectID) error {

		session, cancel, err := factory.Session(10 * time.Second)

		if err != nil {
			return derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		grant := model.NewOAuthUserToken()
		return factory.OAuthUserToken().LoadByID(session, userID, grantID, &grant)
	}
}
