package handler

import (
	"net/http"

	"github.com/EmissarySocial/emissary/build"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/honeypot"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// GetRegister generates an echo.HandlerFunc that handles GET /register requests
func GetRegister(ctx *steranko.Context, factory *service.Factory, session data.Session, readOnlyDomain *model.Domain, registration *model.Registration) error {

	const location = "handler.GetRegister"

	// If the user is already signed in, then just forward to their home page
	if authorization := getAuthorization(ctx); authorization.IsAuthenticated() {
		return ctx.Redirect(http.StatusFound, "/@me")
	}

	// Build the registration form
	actionID := getActionID(ctx)

	b, err := build.NewRegistration(factory, session, ctx.Request(), ctx.Response(), registration, actionID)

	if err != nil {
		return derp.Wrap(err, location, "Creating Builder")
	}

	// Return a response to the client
	if err := build.AsHTML(ctx, factory, b, build.ActionMethodGet); err != nil {
		return derp.Wrap(err, location, "Building HTML")
	}

	return nil
}

// PostRegister accepts a registration form, and begins the sign-up process for a new User
func PostRegister(ctx *steranko.Context, factory *service.Factory, session data.Session, readOnlyDomain *model.Domain, registration *model.Registration) error {

	const location = "handler.PostRegister"

	// Prevent obviously malicious requests
	if err := honeypot.Validate(ctx.Request(), "firstName", "lastName", "fullName", "phoneNumber", "address1", "address2", "city", "state", "postalCode", "country"); err != nil {
		derp.Report(err)

		return inlineError(ctx, "Username taken.  Please choose again.")
	}

	// Collect user input into a transaction
	txn := model.NewRegistrationTxn()

	if err := ctx.Bind(&txn); err != nil {
		return derp.Wrap(err, location, "Binding user input")
	}

	// Validate the transaction
	if err := factory.Registration().Validate(session, factory.User(), readOnlyDomain, txn); err != nil {
		return registrationRefused(ctx, factory.DigitalDome(), derp.Wrap(err, location, "Validating registration"))
	}

	// RULE: A failed welcome email is shown in the form, because htmx discards a 500 without a word
	if err := factory.Email().SendWelcome(session, txn); err != nil {
		return welcomeEmailFailed(ctx, derp.Wrap(err, location, "Sending welcome email"))
	}

	// Build confirmation response
	b, err := build.NewRegistration(factory, session, ctx.Request(), ctx.Response(), registration, "confirm")

	if err != nil {
		return derp.Wrap(err, location, "Creating Builder")
	}

	if err := build.AsHTML(ctx, factory, b, build.ActionMethodGet); err != nil {
		return derp.Wrap(err, location, "Building HTML")
	}

	// Report success to the client
	return nil
}

// clientBlocker is the part of the Digital Dome that counts a refused request against its client
type clientBlocker interface {
	Block(request *http.Request)
}

// registrationRefused shows a refused registration form the reason, and counts a wrong secret against the client
func registrationRefused(ctx echo.Context, blocker clientBlocker, err error) error {

	// RULE: A wrong secret is a guess, so it counts toward the Dome's block on the client IP (BUG-006150).
	// The visitor's own mistake is not reported to the error log
	if derp.IsForbidden(err) {
		blocker.Block(ctx.Request())
		return inlineError(ctx, derp.RootMessage(err))
	}

	// Any other refusal is reported, then shown in the form
	derp.Report(err)
	return inlineError(ctx, derp.RootMessage(err))
}

// welcomeEmailFailedMessage tells a visitor that their registration stopped because its email could not be sent
const welcomeEmailFailedMessage = "We could not send your confirmation email, so your registration was not completed. Please try again later."

// welcomeEmailFailed reports a failed welcome email and tells the visitor, in the form, that registration did not complete
func welcomeEmailFailed(ctx echo.Context, err error) error {

	// Report the error for the site's operators
	derp.Report(err)

	// RULE: The visitor sees fixed text, because the send error can quote an address or the SMTP setup
	return inlineError(ctx, welcomeEmailFailedMessage)
}

// GetCompleteRegistration finalizes a registration request by processing a JWT token passed from the confirmation email to the query string.
func GetCompleteRegistration(ctx *steranko.Context, factory *service.Factory, session data.Session, readOnlyDomain *model.Domain, registration *model.Registration) error {

	const location = "handler.GetCompleteRegistration"

	// Parse the JWT token from the query string
	claims := jwt.MapClaims{}

	if err := factory.JWT().ParseToken(ctx.QueryParam("token"), &claims); err != nil {

		// An expired, altered, or truncated link is the visitor's problem (BUG-006106)
		if derp.IsClientError(err) {
			return executeDomainTemplate(ctx, factory, session, "register-complete-invalid")
		}

		// A key that cannot be loaded is a server fault, and is reported (BUG-006216)
		return derp.Wrap(err, location, "Parsing welcome token")
	}

	// Parse the Registration Transaction from the JWT token
	txn := model.ParseRegistrationFromClaims(claims)

	// Validate the registration transaction. The token's signature stands in for the Domain's secret
	if err := factory.Registration().ValidateSigned(session, factory.User(), txn); err != nil {

		if derp.IsClientError(err) {
			return executeDomainTemplate(ctx, factory, session, registrationRefusedPage(session, factory.User(), txn, "register-complete-invalid"))
		}

		return derp.Wrap(err, location, "Validating registration")
	}

	// Register the new User
	registrationService := factory.Registration()
	user, err := registrationService.Register(session, factory.Group(), factory.User(), readOnlyDomain, txn, true)

	if err != nil {

		// RULE: A save that lost a race to the same account or username gets the same page as a refusal
		if derp.IsClientError(err) {
			if pageName := registrationRefusedPage(session, factory.User(), txn, ""); pageName != "" {
				return executeDomainTemplate(ctx, factory, session, pageName)
			}
		}

		return derp.Wrap(err, location, "Registering new User")
	}

	// Try to sign-in with the new user's account
	if err := factory.Steranko(session).SigninUser(ctx, &user); err != nil {
		return derp.Wrap(err, location, "Signing in user")
	}

	// RULE: The welcome link lands on the new User's profile, never a settings page (service/AGENTS.md)
	return ctx.Redirect(http.StatusFound, "/@me")
}

// registrationLookup is the part of the User service that explains a refused welcome link
type registrationLookup interface {
	LoadByID(session data.Session, userID primitive.ObjectID, result *model.User) error
	UsernameExists(session data.Session, userID primitive.ObjectID, username string) (bool, error)
}

// registrationRefusedPage returns the Theme page that explains why a welcome link cannot create its
// account, or otherwise when neither the account nor its username exists
func registrationRefusedPage(session data.Session, userService registrationLookup, txn model.RegistrationTxn, otherwise string) string {

	// The token's own account exists, so this link was used already (a second click, or a mail scanner)
	if userID, err := primitive.ObjectIDFromHex(txn.UserID); err == nil {
		user := model.NewUser()
		if err := userService.LoadByID(session, userID, &user); err == nil {
			return "register-complete-used"
		}
	}

	// Someone else holds the username, in any letter case.
	// A failed lookup shows the general page, since this only picks which explanation to show.
	if txn.Username != "" {
		if taken, err := userService.UsernameExists(session, primitive.NilObjectID, txn.Username); err == nil && taken {
			return "register-complete-taken"
		}
	}

	return otherwise
}

// PostUpdateRegistration generates an echo.HandlerFunc that handles POST /register requests
func PostUpdateRegistration(ctx *steranko.Context, factory *service.Factory, session data.Session, readOnlyDomain *model.Domain, registration *model.Registration) error {

	const location = "handler.PostUpdateRegistration"

	// Collect User info
	userInfo := struct {
		Source   string `json:"source"`
		SourceID string `json:"sourceId"`
	}{}

	if err := ctx.Bind(&userInfo); err != nil {
		return derp.Wrap(err, location, "Binding user input")
	}

	// Collect transaction info
	txn := model.NewRegistrationTxn()

	if err := ctx.Bind(&txn); err != nil {
		return derp.Wrap(err, location, "Binding user input")
	}

	// Validate the Transaction
	secret := readOnlyDomain.RegistrationData.GetString("secret")

	if secret == "" {
		return derp.NotFound(location, "Secret not found")
	}

	// RULE: A wrong secret answers 403, which the Dome counts against the client IP (BUG-006150)
	if !txn.MatchesSecret(secret) {
		return derp.Forbidden(location, "Invalid Registration Transaction")
	}

	if txn.IsInvalid() {
		return derp.BadRequest(location, "Invalid Registration Transaction")
	}

	// Update the User' registration
	registrationService := factory.Registration()

	if err := registrationService.UpdateRegistration(session, factory.Group(), factory.User(), readOnlyDomain, userInfo.Source, userInfo.SourceID, txn); err != nil {
		return derp.Wrap(err, location, "Updating user registration")
	}

	return ctx.NoContent(200)
}
