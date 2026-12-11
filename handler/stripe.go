package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/stripeapi"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/stripe/stripe-go/v78"
	"github.com/stripe/stripe-go/v78/webhook"
)

/*

// PostCheckoutWebhook processes inbound webhook events for a specific MerchantAccount
func PostStripeWebhook_Checkout(ctx *steranko.Context, factory *service.Factory, session data.Session, merchantAccount *model.MerchantAccount) error {

	const location = "handler.PostStripeWebhook_Checkout"

	// RULE: MerchantAccount must be a STRIPE or STRIPE CONNECT account
	if merchantAccount.Type != model.ConnectionProviderStripe {
		return derp.NotImplemented(location, "This Webhook handler is only valid for Stripe accounts")
	}

	// Retrieve the Merchant Account from the database
	merchantAccountService := factory.MerchantAccount()

	// Retrieve the webhook signing key from the Vault
	vault, err := merchantAccountService.DecryptVault(merchantAccount, "webhookSecret")

	if err != nil {
		return derp.Wrap(err, location, "Decrypting webhook secret")
	}

	if err = stripe_ProcessWebhook(factory, session, ctx.Request(), vault.GetString("webhookSecret"), merchantAccount.LiveMode); err != nil {

		// Suppress errors from subscriptions that are not found on this server
		if derp.IsNotFound(err) {
			return nil
		}

		// All other errors are reported to the caller
		return derp.Wrap(err, location, "Processing webhook data")
	}

	// Success. WebHook complete.
	return ctx.NoContent(http.StatusOK)
}
*/
// stripe_ProcessWebhook processes checkout and subscription webhook events from Stripe
func stripe_ProcessWebhook(factory *service.Factory, session data.Session, request *http.Request, webhookSecret string, liveMode bool) error {

	const location = "handler.stripe_ProcessWebhook"

	// Parse the request body into a Stripe event
	event, err := stripe_UnmarshalEvent(request, webhookSecret, liveMode)

	if err != nil {
		return derp.Wrap(err, location, "Unmarshalling Stripe event")
	}

	switch {

	case strings.HasPrefix(string(event.Type), "checkout.session."):
		return stripe_ProcessCheckoutEvent(factory, session, event)

	case strings.HasPrefix(string(event.Type), "customer.subscription."):
		return stripe_ProcessSubscriptionEvent(factory, session, event)
	}

	// Ignore all other events
	return nil
}

// stripe_ProcessCheckoutEvent grants or revokes the Privilege for a Checkout Session, and emails the
// buyer a signin link when it grants one
func stripe_ProcessCheckoutEvent(factory *service.Factory, session data.Session, event stripe.Event) error {

	const location = "handler.stripe_ProcessCheckoutEvent"

	// Grant or revoke the Privilege, as Stripe reports the payment
	result, err := factory.MerchantAccount().ReceiveStripeCheckoutEvent(session, event)

	if err != nil {
		return derp.Wrap(err, location, "Receiving checkout event")
	}

	// RULE: Only the call that granted the Privilege sends the link, so a retried event sends nothing
	if result.Status != service.CheckoutStatusGranted {
		return nil
	}

	// Send the buyer a one-time signin link to claim the purchase
	privilege := result.Privilege

	if err := factory.Identity().SendGuestCode(session, nil, privilege.IdentifierType, privilege.IdentifierValue); err != nil {
		return derp.Wrap(err, location, "Sending guest code to claim purchase", privilege.PrivilegeID)
	}

	// Signed, sealed, delivered
	return nil
}

// stripe_ProcessSubscriptionEvent removes the Privilege for a Stripe Subscription that is no longer active
func stripe_ProcessSubscriptionEvent(factory *service.Factory, session data.Session, event stripe.Event) error {

	const location = "handler.stripe_ProcessSubscriptionEvent"

	// RULE: The event must carry its data
	if event.Data == nil {
		return derp.BadRequest(location, "Event has no data", event.ID)
	}

	// Unpack the Subscription from the Webhook event
	var subscription stripe.Subscription
	if err := json.Unmarshal(event.Data.Raw, &subscription); err != nil {
		return derp.Wrap(err, location, "Unmarshalling subscription data")
	}

	// Load the Privilege associated with this Stripe Subscription.
	privilege := model.NewPrivilege()
	if err := factory.Privilege().LoadByRemotePurchaseID(session, subscription.ID, &privilege); err != nil {
		return derp.Wrap(err, location, "Loading privilege")
	}

	// If the underlying Subscription is no longer active, then remove the Privilege
	if isActive := stripeapi.SubscriptionIsActive(subscription); !isActive {

		if err := factory.Privilege().Delete(session, &privilege, "Updated via WebHook"); err != nil {
			return derp.Wrap(err, location, "Syncing privilege records")
		}
	}

	// Successfully processed the WebHook event
	return nil
}

// stripe_UnmarshalEvent reads and signature-verifies an inbound Stripe webhook payload
func stripe_UnmarshalEvent(request *http.Request, webhookSecret string, liveMode bool) (stripe.Event, error) {

	const location = "service.MerchantAccount.stripe_UnmarshalEvent"

	// Read the request Body as a byte array
	reader := io.LimitReader(request.Body, 65535)
	body, err := io.ReadAll(reader)

	if err != nil {
		return stripe.Event{}, derp.Wrap(err, location, "Reading request body")
	}

	defer derp.ReportFunc(request.Body.Close)

	// For regular LIVE requests, use the Stripe library to validate the event
	if liveMode {

		result, err := webhook.ConstructEvent(body, request.Header.Get("Stripe-Signature"), webhookSecret)

		if err != nil {
			return stripe.Event{}, derp.Wrap(err, location, "Parsing webhook event")
		}

		return result, nil
	}

	// For testmode requests, just unmarshal the body directly
	result := stripe.Event{}

	if err := json.Unmarshal(body, &result); err != nil {
		return stripe.Event{}, derp.Wrap(err, location, "Unmarshalling webhook event")
	}

	return result, nil
}
