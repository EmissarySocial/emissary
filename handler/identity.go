package handler

import (
	"net/http"

	"github.com/EmissarySocial/emissary/build"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/html"
	"github.com/benpate/steranko"
)

// GetIdentity handles GET request for the /@guest route
func GetIdentity(ctx *steranko.Context, factory *service.Factory, session data.Session, identity *model.Identity) error {
	return buildIdentity(ctx, factory, session, identity, build.ActionMethodGet)
}

// PostIdentity handles POST request for the /@guest route
func PostIdentity(ctx *steranko.Context, factory *service.Factory, session data.Session, identity *model.Identity) error {
	return buildIdentity(ctx, factory, session, identity, build.ActionMethodPost)
}

// buildIdentity is the common function that handles both GET and POSt requests for the /@guest route.
func buildIdentity(ctx *steranko.Context, factory *service.Factory, session data.Session, identity *model.Identity, actionMethod build.ActionMethod) error {
	const location = "handler.buildIdentity"

	// Create a builder
	actionID := getActionID(ctx)
	builder, err := build.NewIdentity(factory, session, ctx.Request(), ctx.Response(), identity, actionID)

	if err != nil {
		return derp.Wrap(err, location, "Creating builder")
	}

	// Build the HTML response
	if err := build.AsHTML(ctx, factory, builder, actionMethod); err != nil {
		return derp.Wrap(err, location, "Building page")
	}

	return ctx.NoContent(http.StatusOK)
}

// GetPrivilegeDelete renders the confirmation prompt for canceling a guest Privilege
func GetPrivilegeDelete(ctx *steranko.Context, factory *service.Factory, session data.Session, identity *model.Identity, privilege *model.Privilege) error {

	if privilege.IsRecurring() {
		b := html.New()
		b.H1()
		b.I().Class("bi bi-exclamation-triangle-fill margin-right-sm").Close()
		b.Span().InnerText("Confirm Cancelation").Close()
		b.Close()

		b.Div().InnerText("If you cancel this subscription, it will take effect immediately and you will lose access to any content you have purchased.  There is NO UNDO.").Close()

		b.Div().Class("margin-top-lg")
		b.Button().Class("warning").Data("hx-post", ctx.Request().URL.String())
		b.Span().Class("htmx-request-hide").InnerText("Cancel Subscription Now").Close()
		b.Span().Class("htmx-request-show")
		b.Span().InnerHTML(factory.Icons().Get("loading")).Close()
		b.Span().InnerText("Canceling...").Close()
		b.Close()
		b.Close()
		b.Button().Script("on click trigger closeModal").InnerText("Keep Subscription").Close()
		b.CloseAll()

		result := build.WrapModal(ctx.Response().Writer, b.String())
		return ctx.HTML(http.StatusOK, result)
	}

	user := model.NewUser()
	if err := factory.User().LoadByID(session, privilege.UserID, &user); err != nil {
		return derp.Wrap(err, "handler.GetPrivilegeDelete", "Loading User for Privilege", privilege.PrivilegeID)
	}

	b := html.New()
	b.H1().InnerText("How to Request a Refund:").Close()
	b.Div()
	b.Span().InnerText("Automatic refunds are not available for digital goods. To request a refund, please email ").Close()
	b.A("mailto:" + user.EmailAddress).InnerText(user.EmailAddress).Close()
	b.Span().InnerText(" directly.").Close()
	b.Close()

	b.Div().Class("margin-top-lg")
	b.Button().Script("on click trigger closeModal").InnerText("Close Window").Close()
	b.CloseAll()

	result := build.WrapModal(ctx.Response().Writer, b.String())
	return ctx.HTML(http.StatusOK, result)

}

// PostPrivilegeDelete cancels a guest Privilege, ending any recurring subscription behind it
func PostPrivilegeDelete(ctx *steranko.Context, factory *service.Factory, session data.Session, identity *model.Identity, privilege *model.Privilege) error {

	const location = "handler.PostPrivilegeDelete"

	if !privilege.IsRecurring() {
		return derp.BadRequest(location, "Privilege is not recurring", privilege.PrivilegeID)
	}

	// Cancel the privilege
	if err := factory.Privilege().Cancel(session, privilege); err != nil {
		return derp.Wrap(err, location, "Cancelling privilege", privilege.PrivilegeID)
	}

	// Close the modal and refresh the page
	return closeModalAndRefreshPage(ctx)
}

// GetIdentitySignin displays the Signin page for guest Identities
func GetIdentitySignin(ctx *steranko.Context, factory *service.Factory, session data.Session) error {
	return executeDomainTemplate(ctx, factory, session, "guest-signin")
}

// PostIdentitySignin accepts POST from the guest Signin page, and sends
// guest signin codes to the email/handle provided by the user.
func PostIdentitySignin(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.PostIdentitySignin"

	// Collect parameters from the request
	identityService := factory.Identity()
	identifier := ctx.FormValue("identifier")
	identifierType := identityService.GuessIdentifierType(identifier)

	if identifierType == "" {
		return derp.BadRequest(location, "Unrecognized Identifier Type", identifierType)
	}

	// Create and send a guest signin code
	if err := identityService.SendGuestCode(session, nil, identifierType, identifier); err != nil {

		// Report the error for debugging...
		derp.Report(derp.Wrap(err, location, "Sending Guest Code"))

		// Report errors to the caller
		return inlineError(ctx, "Can't send guest code. Please double check your address.")
	}

	// Write a response to the caller
	b := html.New()
	b.H1().InnerText("Please check your inbox").Close()
	b.Div().InnerText("Your signin code should be delivered to your inbox in just a moment. Please click the link you find there to sign in.").Close()
	ctx.Response().Header().Set("Hx-Retarget", "#response")

	// Done!
	return ctx.HTML(http.StatusOK, b.String())
}

// GetIdentitySigninWithJWT renders the page a guest link opens. It changes nothing: the visitor's
// Continue button POSTs back to the same address
func GetIdentitySigninWithJWT(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.GetIdentitySigninWithJWT"

	code, action, err := redeemGuestLink(ctx, factory, session)

	if err != nil {
		return derp.Wrap(err, location, "Reading guest link")
	}

	return renderGuestLink(ctx, factory, session, code, action, "")
}

// PostIdentitySigninWithJWT redeems a guest link once the visitor has pressed Continue
func PostIdentitySigninWithJWT(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.PostIdentitySigninWithJWT"

	// RULE: Decide again from the request, because the session may have changed since the page was drawn
	code, action, err := redeemGuestLink(ctx, factory, session)

	if err != nil {
		return derp.Wrap(err, location, "Reading guest link")
	}

	switch action {

	case guestLinkCurrent:
		return ctx.Redirect(http.StatusSeeOther, "/@guest")

	case guestLinkMember:
		return ctx.Redirect(http.StatusSeeOther, "/signin")

	case guestLinkSignIn, guestLinkSwitch:
		return signInGuest(ctx, factory, session, code)

	case guestLinkFill:
		return fillGuestIdentifier(ctx, factory, session, code)
	}

	// Every refusal draws the same page the GET did
	return renderGuestLink(ctx, factory, session, code, action, "")
}

// redeemGuestLink parses the guest link in the request and decides what it does for this session
func redeemGuestLink(ctx *steranko.Context, factory *service.Factory, session data.Session) (guestCode, guestLinkAction, error) {

	const location = "handler.redeemGuestLink"

	code, err := parseGuestCode(ctx.QueryParam("token"), factory.JWT().FindKey)

	if err != nil {

		// An expired or altered link gets its own page, and is not an error
		if derp.IsClientError(err) {
			return guestCode{}, guestLinkInvalid, nil
		}

		// A key that cannot be loaded is a server fault, and is reported (BUG-006216)
		return guestCode{}, "", derp.Wrap(err, location, "Parsing guest link")
	}

	identityService := factory.Identity()
	linkIdentity := model.NewIdentity()
	isMemberValue := false

	if code.isAddCode() {

		// An add link names its Identity, which must still exist
		if err := identityService.LoadByID(session, code.IdentityID, &linkIdentity); err != nil {

			if derp.IsNotFound(err) {
				return code, decideGuestLink(getAuthorization(ctx), code, nil, false), nil
			}

			return guestCode{}, "", derp.Wrap(err, location, "Loading Identity named by guest link")
		}

		return code, decideGuestLink(getAuthorization(ctx), code, &linkIdentity, false), nil
	}

	// A sign-in link names its Identity by the identifier it proves, which may not exist yet
	found := true

	if err := identityService.LoadByIdentifier(session, code.Type, code.Address, &linkIdentity); err != nil {

		if !derp.IsNotFound(err) {
			return guestCode{}, "", derp.Wrap(err, location, "Loading Identity by identifier")
		}

		found = false
	}

	isMemberValue, err = identityService.BelongsToMember(session, code.Type, code.Address)

	if err != nil {
		return guestCode{}, "", derp.Wrap(err, location, "Checking for a member's identifier")
	}

	if !found {
		return code, decideGuestLink(getAuthorization(ctx), code, nil, isMemberValue), nil
	}

	return code, decideGuestLink(getAuthorization(ctx), code, &linkIdentity, isMemberValue), nil
}

// signInGuest signs this browser in as the guest Identity that holds the code's identifier, creating it if necessary
func signInGuest(ctx *steranko.Context, factory *service.Factory, session data.Session, code guestCode) error {

	const location = "handler.signInGuest"

	identity, err := factory.Identity().LoadOrCreate(session, "", code.Type, code.Address)

	if err != nil {
		return derp.Wrap(err, location, "Loading or creating Identity")
	}

	// RULE: A member's Identity never makes a guest session, even one adopted since the page was drawn (D4)
	if identity.IsOwned() {
		return ctx.Redirect(http.StatusSeeOther, "/signin")
	}

	// RULE: Start from a fresh Authorization, so the cookie carries the guest Identity and nothing
	// else. Replacing the cookie signs out whatever session this browser held (BUG-314 §6)
	authorization := model.NewAuthorization()
	authorization.IdentityID = identity.IdentityID

	// Every session names the domain that signed it (BUG-305)
	if err := factory.JWT().Stamp(&authorization); err != nil {
		return derp.Wrap(err, location, "Naming this domain in the guest session")
	}

	if err := factory.Steranko(session).SetCookie(ctx, authorization); err != nil {
		return derp.Wrap(err, location, "Setting authorization cookie")
	}

	return ctx.Redirect(http.StatusSeeOther, "/@guest")
}

// fillGuestIdentifier adds the code's identifier to the empty slot of the guest Identity that asked for it
func fillGuestIdentifier(ctx *steranko.Context, factory *service.Factory, session data.Session, code guestCode) error {

	const location = "handler.fillGuestIdentifier"

	identityService := factory.Identity()
	identity := model.NewIdentity()

	if err := identityService.LoadByID(session, code.IdentityID, &identity); err != nil {
		return derp.Wrap(err, location, "Loading Identity", code.IdentityID)
	}

	if err := identityService.FillIdentifier(session, &identity, code.Type, code.Address); err != nil {

		// A refusal is shown to the guest, who can act on it
		if derp.IsClientError(err) {
			return renderGuestLink(ctx, factory, session, code, guestLinkRefuse, derp.RootMessage(err))
		}

		return derp.Wrap(err, location, "Filling identifier", code.IdentityID)
	}

	return ctx.Redirect(http.StatusSeeOther, "/@guest")
}

// renderGuestLink draws the page that says what a guest link does, or why it cannot
func renderGuestLink(ctx *steranko.Context, factory *service.Factory, session data.Session, code guestCode, action guestLinkAction, message string) error {

	const location = "handler.renderGuestLink"

	currentAccount, err := currentAccountName(ctx, factory, session)

	if err != nil {
		return derp.Wrap(err, location, "Naming the current account")
	}

	builder := build.NewGuestLink(factory, session, ctx.Request(), ctx.Response(), string(action), code.Address, currentAccount, message)
	return executeThemeTemplate(ctx, factory, "guest-signin-confirm", builder)
}

// currentAccountName names the account this browser is signed in to, or "" when it has none
func currentAccountName(ctx *steranko.Context, factory *service.Factory, session data.Session) (string, error) {

	const location = "handler.currentAccountName"

	authorization := getAuthorization(ctx)

	if authorization.IsAuthenticated() {

		user := model.NewUser()

		if err := factory.User().LoadByID(session, authorization.UserID, &user); err != nil {
			return "", derp.Wrap(err, location, "Loading signed-in User")
		}

		return "@" + user.Username, nil
	}

	if authorization.IdentityID.IsZero() {
		return "", nil
	}

	identity := model.NewIdentity()

	if err := factory.Identity().LoadByID(session, authorization.IdentityID, &identity); err != nil {

		// A guest whose Identity is gone is named as a guest, and is signed out by Continue
		if derp.IsNotFound(err) {
			return "a guest profile", nil
		}

		return "", derp.Wrap(err, location, "Loading signed-in Identity")
	}

	return identity.Name, nil
}

// PostIdentityIdentifier allows guests to edit the identifiers for their Identity.
func PostIdentityIdentifier(ctx *steranko.Context, factory *service.Factory, session data.Session, identity *model.Identity) error {

	const location = "handler.PostIdentityIdentifier"

	// RULE: A member's Identity is filled from their User record, never by a link or a form (BUG-314 §7)
	if getAuthorization(ctx).IsAuthenticated() || identity.IsOwned() {
		return inlineError(ctx, "Your account settings manage these. Change them there.")
	}

	// Get the identifier type and value from the request
	identifierType := ctx.FormValue("identifierType")
	identifierValue := ctx.FormValue("identifier") // nolint:scopeguard
	identityService := factory.Identity()

	// If we're setting a new identifier, then send a guest code to the user
	if identifierValue != "" {

		if err := identityService.SendGuestCode(session, identity, identifierType, identifierValue); err != nil {

			// A refusal is shown to the guest, who can act on it
			if derp.IsClientError(err) {
				return inlineError(ctx, derp.RootMessage(err))
			}

			derp.Report(derp.Wrap(err, location, "Setting identifier on Identity"))
			return inlineError(ctx, "Unable to send signin code.")
		}

		return ctx.Redirect(http.StatusSeeOther, "/@guest/confirm")
	}

	// Fall through means we're deleting an existing identifier
	identity.SetIdentifier(identifierType, "")

	// RULE: A guest keeps at least one identifier, or nobody can sign in to it again (BUG-314 §7)
	if identity.IsEmpty() {
		return inlineError(ctx, "This is how you sign in to this guest profile, so it can't be removed. To use a different one, sign out and then sign in with it.")
	}

	if err := identityService.Save(session, identity, "Removed identifier: "+identifierType); err != nil {
		return derp.Wrap(err, location, "Saving Identity", identity.IdentityID)
	}

	return closeModalAndRefreshPage(ctx)
}
