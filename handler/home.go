package handler

import (
	"net/http"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
)

// GetHome redirects a visitor to the home page configured for this Domain
func GetHome(serverFactory *server.Factory) echo.HandlerFunc {

	const location = "handler.GetHome"

	// WithFactory reads the session cookie and detaches OAuth access tokens. It refuses a
	// personalized hostname, so only the Domain branch below goes through it.
	domainHome := WithFactory(serverFactory, getHome_Domain)

	return func(ctx echo.Context) error {

		// If this is a valid domain, then redirect to the user's home page. (Handles 99% of requests)
		if _, err := serverFactory.ByContext(ctx); err == nil {
			return domainHome(ctx)
		}

		// Otherwise, look up the hostname to see if this is a personalized domain (Like: yomama.server.social)
		hostname := serverFactory.Hostname(ctx.Request())
		parentFactory, username, err := serverFactory.ByPersonalizedHostname(hostname)

		if err != nil {
			return derp.Wrap(err, location, "Hostname not found", "hostname: "+hostname)
		}

		// RULE: Forward ONLY to a User that exists.  The parent hostname alone cannot tell a
		// personalized domain from a subdomain that used to be a Domain of its own, so a redirect
		// issued without this reports an outage to the visitor as somebody else's 404 (BUG-142)
		session, err := parentFactory.Server().Session(ctx.Request().Context())

		if err != nil {
			return derp.Wrap(err, location, "Opening database session", "hostname: "+hostname)
		}

		defer session.Close()

		user := model.NewUser()

		if err := parentFactory.User().LoadByUsername(session, username, &user); err != nil {
			return derp.MisdirectedRequest(location, "Hostname not found", "hostname: "+hostname)
		}

		// Forward the visitor to this User's profile on the parent Domain
		return ctx.Redirect(http.StatusTemporaryRedirect, parentFactory.Host()+"/@"+username)
	}
}

// getHome_Domain redirects the caller to the home page this Domain names for how they are signed in
func getHome_Domain(ctx *steranko.Context, factory *service.Factory, session data.Session) error {
	return ctx.Redirect(http.StatusTemporaryRedirect, homePage(ctx, factory.Domain().Cached()))
}

// homePage returns the home page that a Domain names for the caller's session
func homePage(ctx *steranko.Context, readOnlyDomain *model.Domain) string {
	authorization := getAuthorization(ctx)
	return readOnlyDomain.DefaultPage(authorization)
}
