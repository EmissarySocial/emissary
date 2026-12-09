package handler

import (
	"net/http"
	"net/url"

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

// GetVerifyEmailWithJWT records the proof that a verify-email link carries, and sends the User on to their guest page
func GetVerifyEmailWithJWT(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.GetVerifyEmailWithJWT"

	user, err := factory.User().VerifyEmailToken(session, ctx.Param("jwt"))

	if err != nil {

		// An expired, altered, or outdated link gets its own page; anything else is a server fault
		if derp.IsClientError(err) {
			return executeDomainTemplate(ctx, factory, session, "verify-email-invalid")
		}

		return derp.Wrap(err, location, "Verifying email address")
	}

	// A User who is signed in as this account reaches their guest page straight away
	if getAuthorization(ctx).UserID == user.UserID {
		return ctx.Redirect(http.StatusSeeOther, "/@guest")
	}

	// Anyone else signs in first, then lands on the guest page
	return ctx.Redirect(http.StatusSeeOther, verifiedSigninURL(user.Username))
}

// verifiedSigninURL returns the sign-in page, saying that the address is verified and leading on to the guest page
func verifiedSigninURL(username string) string {
	return "/signin?message=email-verified&username=" + url.QueryEscape(username) + "&next=" + url.QueryEscape("/@guest")
}

// verifyEmailURL returns the verify-email page, with the username filled in
func verifyEmailURL(username string) string {
	return "/signin/verify-email?username=" + url.QueryEscape(username)
}
