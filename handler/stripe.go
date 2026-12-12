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

// stripe_ProcessWebhook processes checkout and subscription webhook events from Stripe
func stripe_ProcessWebhook(factory *service.Factory, session data.Session, request *http.Request, webhookSecret string) error {

	const location = "handler.stripe_ProcessWebhook"

	// Parse the request body into a Stripe event
	event, err := stripe_UnmarshalEvent(request, webhookSecret)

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
func stripe_UnmarshalEvent(request *http.Request, webhookSecret string) (stripe.Event, error) {

	const location = "handler.stripe_UnmarshalEvent"

	defer derp.ReportFunc(request.Body.Close)

	// RULE: Anyone can sign with an empty secret, so a missing secret refuses every event
	if webhookSecret == "" {
		return stripe.Event{}, derp.BadRequest(location, "No webhook signing secret is stored")
	}

	// Read the request Body as a byte array
	reader := io.LimitReader(request.Body, 65535)
	body, err := io.ReadAll(reader)

	if err != nil {
		return stripe.Event{}, derp.Wrap(err, location, "Reading request body")
	}

	// RULE: Every event is verified, in sandbox and live mode alike (BUG-003347)
	result, err := webhook.ConstructEvent(body, request.Header.Get("Stripe-Signature"), webhookSecret)

	if err != nil {
		return stripe.Event{}, derp.Wrap(err, location, "Verifying webhook signature", derp.WithBadRequest())
	}

	return result, nil
}
