package mastodon

import (
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// PostApplication implements the Mastodon "create an application" endpoint, registering a new OAuth client
func PostApplication(serverFactory *server.Factory) func(model.Authorization, txn.PostApplication) (object.Application, error) {

	const location = "handler.mastodon_PostApplication"

	return func(authorization model.Authorization, t txn.PostApplication) (object.Application, error) {

		// Get the domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Application{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Application{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Collect OAuth Application from the request
		oauthClient := model.NewOAuthClient()
		oauthClient.Name = t.ClientName
		oauthClient.Website = t.Website
		oauthClient.RedirectURIs = applicationRedirectURIs(t.RedirectURIs)
		oauthClient.Scopes = applicationScopes(t.Scopes)
		oauthClient.MastodonAPIClient = true

		// Save the application to the database
		oauthClientService := factory.OAuthClient()
		if err := oauthClientService.Save(session, &oauthClient, "Created via Mastodon API"); err != nil {
			return object.Application{}, derp.Wrap(err, location, "Saving application")
		}

		// Success
		return oauthClient.Toot(), nil
	}
}

// applicationScopes reads an app's requested scopes, which Mastodon separates by spaces and defaults to "read"
func applicationScopes(value string) []string {

	// RULE: Fields drops the empty scopes that a doubled or trailing space would leave
	if scopes := strings.Fields(value); len(scopes) > 0 {
		return scopes
	}

	return []string{"read"}
}

// applicationRedirectURIs reads an app's redirect URIs, which Mastodon accepts one per line
func applicationRedirectURIs(value string) []string {

	// A URI cannot hold whitespace, so any run of it separates two of them
	return strings.Fields(value)
}

// GetApplication_VerifyCredentials implements the Mastodon "verify application credentials" endpoint
func GetApplication_VerifyCredentials(serverFactory *server.Factory) func(model.Authorization, txn.GetApplication_VerifyCredentials) (object.Application, error) {

	const location = "handler.mastodon_GetApplication_VerifyCredentials"

	return func(auth model.Authorization, t txn.GetApplication_VerifyCredentials) (object.Application, error) {

		// Get the domain factory
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Application{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Application{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Find the client this token was issued to
		clientID, err := tokenClientID(auth, func(userID primitive.ObjectID, grantID primitive.ObjectID) (model.OAuthUserToken, error) {
			grant := model.NewOAuthUserToken()
			err := factory.OAuthUserToken().LoadByID(session, userID, grantID, &grant)
			return grant, err
		})

		if err != nil {
			return object.Application{}, derp.Wrap(err, location, "Finding the token's client")
		}

		// Load the client record from the database
		result := model.NewOAuthClient()

		if err := factory.OAuthClient().LoadByClientID(session, clientID, &result); err != nil {
			return object.Application{}, derp.Wrap(err, location, "Loading application", clientID)
		}

		return verifiedApplication(result), nil
	}
}

// tokenClientID returns the OAuth client a token was issued to: an app token names it, and a User's
// token names the grant that does
func tokenClientID(auth model.Authorization, loadGrant func(userID primitive.ObjectID, grantID primitive.ObjectID) (model.OAuthUserToken, error)) (primitive.ObjectID, error) {

	const location = "handler.mastodon.tokenClientID"

	// An app token carries its client
	if !auth.ClientID.IsZero() {
		return auth.ClientID, nil
	}

	// A User's token carries only its grant, which records the client
	grant, err := loadGrant(auth.UserID, auth.OAuthUserTokenID)

	if err != nil {
		return primitive.NilObjectID, derp.Wrap(err, location, "Loading OAuth grant", auth.OAuthUserTokenID)
	}

	return grant.ClientID, nil
}

// verifiedApplication returns a client as the Mastodon Application that "verify credentials" serves, without its secret
func verifiedApplication(client model.OAuthClient) object.Application {

	result := client.Toot()

	// RULE: A token proves less than the secret does, so a token never reads the secret back
	result.ClientSecret = ""

	return result
}
