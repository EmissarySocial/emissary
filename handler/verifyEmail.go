package handler

import (
	"net/http"

	"github.com/EmissarySocial/emissary/build"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
)

// GetVerifyEmail renders the page that asks which account's email address to verify
func GetVerifyEmail(ctx *steranko.Context, factory *service.Factory, session data.Session) error {
	return executeDomainTemplate(ctx, factory, session, "verify-email")
}

// PostVerifyEmail mails a verify-email link to every User the posted username or email address names
func PostVerifyEmail(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.PostVerifyEmail"

	var transaction struct {
		Identifier string `form:"identifier"`
	}

	if err := ctx.Bind(&transaction); err != nil {
		return derp.Wrap(err, location, "Reading form data")
	}

	userService := factory.User()
	users, err := userService.QueryByUsernameOrEmail(session, transaction.Identifier)

	if err != nil {
		return derp.Wrap(err, location, "Finding Users to verify")
	}

	for index := range users {

		// RULE: As on the password reset, a found account whose mail cannot be sent gets an honest
		// error page, so a broken mail server does not strand the member at an empty inbox
		if err := userService.SendVerifyEmail(session, &users[index]); err != nil {
			derp.Report(derp.Wrap(err, location, "Sending verify-email", users[index].UserID))
			return executeDomainTemplate(ctx, factory, session, "verify-email-error")
		}
	}

	// Uniform answer for "sent" and "no such account"
	return executeDomainTemplate(ctx, factory, session, "verify-email-confirm")
}

// GetVerifyEmailWithJWT checks a verify-email link and asks the User to confirm it.  Nothing changes on GET,
// so a mail scanner that opens the link uses up nothing and proves nothing (BUG-006186)
func GetVerifyEmailWithJWT(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.GetVerifyEmailWithJWT"

	token := ctx.Param("jwt")
	user, err := factory.User().LoadVerifyEmailToken(session, token)

	if err != nil {

		// An expired, altered, used, or outdated link gets its own page; anything else is a server fault
		if derp.IsClientError(err) {
			return executeDomainTemplate(ctx, factory, session, "verify-email-invalid")
		}

		return derp.Wrap(err, location, "Checking verify-email link")
	}

	builder := build.NewVerifyEmail(factory, session, ctx.Request(), ctx.Response(), user, token)
	return executeThemeTemplate(ctx, factory, "verify-email-link", builder)
}

// PostVerifyEmailWithJWT uses up a verify-email link and records its proof, for the signed-in User it names
func PostVerifyEmailWithJWT(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.PostVerifyEmailWithJWT"

	token := ctx.Param("jwt")

	if _, err := factory.User().ConsumeVerifyEmailToken(session, token, getAuthorization(ctx).UserID); err != nil {

		// Anyone not signed in as the link's User goes back to the link's page, which asks them to sign in
		if derp.IsForbidden(err) {
			return ctx.Redirect(http.StatusSeeOther, build.VerifyEmailPath(token))
		}

		if derp.IsClientError(err) {
			return executeDomainTemplate(ctx, factory, session, "verify-email-invalid")
		}

		return derp.Wrap(err, location, "Verifying email address")
	}

	return ctx.Redirect(http.StatusSeeOther, "/@guest")
}
