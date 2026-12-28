package handler

import (
	"net/http"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// GetStripeConnect sends a User to Stripe's onboarding, resuming their unfinished Stripe Connect account if they have one
func GetStripeConnect(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

	const location = "handler.GetStripeConnect"

	merchantAccountID, err := optionalMerchantAccountID(ctx)

	if err != nil {
		return derp.Wrap(err, location, "Reading merchantAccountId")
	}

	onboardingURL, err := factory.MerchantAccount().BeginStripeConnect(session, user.UserID, merchantAccountID)

	if err != nil {

		// RULE: A request the visitor got wrong, such as another User's account, is still answered as their error
		if derp.IsClientError(err) {
			return derp.Wrap(err, location, "Starting Stripe onboarding")
		}

		// RULE: Payments that cannot be set up are the site's failure, not the seller's.  Log it, and
		// show the seller a page that explains it instead of an error message (BUG-006258).
		derp.Report(derp.Wrap(err, location, "Starting Stripe onboarding", user.UserID, merchantAccountID))
		return executeDomainTemplate(ctx, factory, session, "stripe-connect-failed")
	}

	return ctx.Redirect(http.StatusFound, onboardingURL)
}

// GetStripeConnectReturn receives a User back from Stripe's onboarding, and records whether it finished
func GetStripeConnectReturn(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

	const location = "handler.GetStripeConnectReturn"

	merchantAccountID, err := optionalMerchantAccountID(ctx)

	if err != nil {
		return derp.Wrap(err, location, "Reading merchantAccountId")
	}

	// RULE: Stripe's answer only decides a label, so a failure is reported and the User still reaches their settings
	if !merchantAccountID.IsZero() {
		if err := factory.MerchantAccount().RefreshStripeConnectState(session, user.UserID, merchantAccountID); err != nil {
			derp.Report(derp.Wrap(err, location, "Refreshing Stripe onboarding state", merchantAccountID))
		}
	}

	return ctx.Redirect(http.StatusSeeOther, "/@me/settings/payments")
}

// optionalMerchantAccountID reads the merchantAccountId query parameter, which may be absent
func optionalMerchantAccountID(ctx *steranko.Context) (primitive.ObjectID, error) {

	value := ctx.QueryParam("merchantAccountId")

	if value == "" {
		return primitive.NilObjectID, nil
	}

	result, err := primitive.ObjectIDFromHex(value)

	if err != nil {
		return primitive.NilObjectID, derp.BadRequest("handler.optionalMerchantAccountID", "Invalid merchantAccountId", value)
	}

	return result, nil
}

// PostStripeConnectWebhook_Checkout processes inbound webhook events for a specific MerchantAccount
func PostStripeConnectWebhook_Checkout(ctx *steranko.Context, factory *service.Factory, session data.Session, connection *model.Connection) error {

	const location = "handler.PostStripeConnectWebhook_Checkout"

	// RULE: Connection must be a STRIPE CONNECT account
	if connection.ProviderID != model.ConnectionProviderStripeConnect {
		return derp.NotImplemented(location, "This Webhook handler is only valid for Stripe Connect accounts")
	}

	// Retrieve the webhook signing key from the Vault
	vault, err := factory.Connection().DecryptVault(connection, "webhookSecret")

	if err != nil {
		return derp.Wrap(err, location, "Decrypting webhook secret")
	}

	// Process the Stripe WebHook data
	if err = stripe_ProcessWebhook(factory, session, ctx.Request(), vault.GetString("webhookSecret")); err != nil {

		// Suppress errors from subscriptions and checkout sessions that are not found on this server
		if derp.IsNotFound(err) {
			return nil
		}

		// All other errors are reported to the caller
		return derp.Wrap(err, location, "Processing webhook data")
	}

	// Success. WebHook complete.
	return ctx.NoContent(http.StatusOK)
}
