package handler

import (
	"encoding/json"
	"net/http"

	"github.com/EmissarySocial/emissary/build"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/honeypot"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"github.com/golang-jwt/jwt/v5"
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
		derp.Report(derp.Wrap(err, location, "Validating registration"))
		return inlineError(ctx, derp.RootMessage(err))
	}

	// Send Welcome Email that includes the user's registration token
	if err := factory.Email().SendWelcome(session, txn); err != nil {
		return derp.Wrap(err, location, "Sending welcome email")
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

// GetCompleteRegistration finalizes a registration request by processing a JWT token passed from the confirmation email to the query string.
func GetCompleteRegistration(ctx *steranko.Context, factory *service.Factory, session data.Session, readOnlyDomain *model.Domain, registration *model.Registration) error {

	const location = "handler.GetCompleteRegistration"

	// Parse the JWT token from the query string
	tokenString := ctx.QueryParam("token")
	keyFunc := factory.JWT().FindKey
	claims := jwt.MapClaims{}
	token, err := jwt.ParseWithClaims(tokenString, &claims, keyFunc, steranko.JWTValidMethods())

	if err != nil {
		return derp.Wrap(err, location, "Parsing JWT token")
	}

	if !token.Valid {
		return derp.BadRequest(location, "Invalid JWT token")
	}

	// Parse the Registration Transaction from the JWT token
	txn := model.ParseRegistrationFromClaims(claims)

	// Validate the registration transaction. The token's signature stands in for the Domain's secret
	if err := factory.Registration().ValidateSigned(session, factory.User(), txn); err != nil {
		return derp.Wrap(err, location, "Validating registration")
	}

	// Register the new User
	registrationService := factory.Registration()
	user, err := registrationService.Register(session, factory.Group(), factory.User(), readOnlyDomain, txn, true)

	if err != nil {
		event := map[string]any{"eventValidatorError": "Could not register this account. Please try again."}
		eventBytes, _ := json.Marshal(event)
		ctx.Response().Header().Add("HX-Trigger", string(eventBytes))
		return ctx.NoContent(http.StatusOK)
	}

	// Try to sign-in with the new user's account
	if err := factory.Steranko(session).SigninUser(ctx, &user); err != nil {
		return derp.Wrap(err, location, "Signing in user")
	}

	// RULE: The welcome link lands on the new User's profile, never a settings page (service/AGENTS.md)
	return ctx.Redirect(http.StatusFound, "/@me")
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

	if !txn.MatchesSecret(secret) {
		return derp.BadRequest(location, "Invalid Registration Transaction")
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
