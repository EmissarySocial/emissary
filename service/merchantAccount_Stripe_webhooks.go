package service

import (
	"encoding/json"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/stripeapi"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/stripe/stripe-go/v78"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ReceiveStripeCheckoutEvent grants or revokes the Privilege for the Checkout Session that a Stripe
// webhook event names.  It reads the session from Stripe, never from the event.
func (service *MerchantAccount) ReceiveStripeCheckoutEvent(session data.Session, event stripe.Event) (CheckoutResult, error) {

	const location = "service.MerchantAccount.ReceiveStripeCheckoutEvent"

	// RULE: Only these events change what a buyer has paid for
	switch event.Type {

	case stripe.EventTypeCheckoutSessionCompleted,
		stripe.EventTypeCheckoutSessionAsyncPaymentSucceeded,
		stripe.EventTypeCheckoutSessionAsyncPaymentFailed:

	default:
		return CheckoutResult{}, nil
	}

	// RULE: The event must carry its data
	if event.Data == nil {
		return CheckoutResult{}, derp.BadRequest(location, "Event has no data", event.ID)
	}

	// Read only the Checkout Session's ID and metadata from the event
	eventSession := stripe.CheckoutSession{}

	if err := json.Unmarshal(event.Data.Raw, &eventSession); err != nil {
		return CheckoutResult{}, derp.Wrap(err, location, "Unmarshalling checkout session", event.ID, derp.WithBadRequest())
	}

	// Find the MerchantAccount and Product that this server named when it created the session
	merchantAccount, product, err := service.stripe_loadCheckoutMetadata(session, eventSession.Metadata, event.Account)

	if err != nil {
		return CheckoutResult{}, derp.Wrap(err, location, "Loading checkout metadata", event.ID)
	}

	// Load the Checkout Session from Stripe, through the MerchantAccount's own connected account
	checkoutSession, err := service.stripe_loadCheckoutSession(&merchantAccount, eventSession.ID)

	if err != nil {
		return CheckoutResult{}, derp.Wrap(err, location, "Loading checkout session from Stripe", event.ID)
	}

	// A failed asynchronous payment revokes anything granted for it
	if event.Type == stripe.EventTypeCheckoutSessionAsyncPaymentFailed {

		result, err := service.stripe_revokeCheckoutSession(session, checkoutSession)

		if err != nil {
			return CheckoutResult{}, derp.Wrap(err, location, "Revoking checkout session", event.ID)
		}

		return result, nil
	}

	// Everything else grants the Privilege, if the payment has cleared
	result, err := service.stripe_fulfillCheckoutSession(session, &merchantAccount, &product, checkoutSession)

	if err != nil {
		return CheckoutResult{}, derp.Wrap(err, location, "Fulfilling checkout session", event.ID)
	}

	// Cha-ching.
	return result, nil
}

// stripe_loadCheckoutMetadata loads the MerchantAccount and Product named in a Checkout Session's
// metadata, and confirms that both belong to the Stripe account that sent the event
func (service *MerchantAccount) stripe_loadCheckoutMetadata(session data.Session, metadata map[string]string, connectedAccountID string) (model.MerchantAccount, model.Product, error) {

	const location = "service.MerchantAccount.stripe_loadCheckoutMetadata"

	// RULE: A session that this server did not create names no MerchantAccount, and is ignored
	merchantAccountID, err := primitive.ObjectIDFromHex(metadata[stripeCheckoutMetadataMerchantAccountID])

	if err != nil {
		return model.MerchantAccount{}, model.Product{}, derp.NotFound(location, "Checkout session names no MerchantAccount")
	}

	productID, err := primitive.ObjectIDFromHex(metadata[stripeCheckoutMetadataProductID])

	if err != nil {
		return model.MerchantAccount{}, model.Product{}, derp.NotFound(location, "Checkout session names no Product")
	}

	// Load the MerchantAccount
	merchantAccount := model.NewMerchantAccount()

	if err := service.LoadByID(session, merchantAccountID, &merchantAccount); err != nil {
		return model.MerchantAccount{}, model.Product{}, derp.Wrap(err, location, "Loading MerchantAccount", merchantAccountID)
	}

	// RULE: The MerchantAccount must be a Stripe Connect account
	if merchantAccount.Type != model.ConnectionProviderStripeConnect {
		return model.MerchantAccount{}, model.Product{}, derp.NotFound(location, "MerchantAccount is not a Stripe Connect account", merchantAccountID)
	}

	// RULE: The event must come from the MerchantAccount's own connected account, never the platform's
	if connectedAccountID == "" {
		return model.MerchantAccount{}, model.Product{}, derp.NotFound(location, "Event does not come from a connected account", merchantAccountID)
	}

	if service.stripe_getConnectedAccountID(&merchantAccount) != connectedAccountID {
		return model.MerchantAccount{}, model.Product{}, derp.NotFound(location, "Event does not come from this MerchantAccount", merchantAccountID)
	}

	// Load the Product
	product := model.NewProduct()

	if err := service.productService.LoadByID(session, productID, &product); err != nil {
		return model.MerchantAccount{}, model.Product{}, derp.Wrap(err, location, "Loading Product", productID)
	}

	// RULE: The MerchantAccount must sell the Product
	if product.MerchantAccountID != merchantAccount.MerchantAccountID {
		return model.MerchantAccount{}, model.Product{}, derp.NotFound(location, "Product does not belong to this MerchantAccount", productID)
	}

	// Two for one
	return merchantAccount, product, nil
}

// stripe_revokeCheckoutSession revokes the Privilege granted for a Checkout Session whose payment failed
func (service *MerchantAccount) stripe_revokeCheckoutSession(session data.Session, checkoutSession stripe.CheckoutSession) (CheckoutResult, error) {

	const location = "service.MerchantAccount.stripe_revokeCheckoutSession"

	// RULE: Stripe is the authority.  A session that it reports as paid is not revoked.
	if stripeapi.CheckoutSessionIsPaid(checkoutSession) {
		return CheckoutResult{}, nil
	}

	// Find the Privilege granted for this purchase, if there is one
	privilege := model.NewPrivilege()

	if err := service.privilegeService.LoadByRemotePurchaseID(session, stripe_remotePurchaseID(checkoutSession), &privilege); err != nil {

		// Nothing was granted, so there is nothing to revoke
		if derp.IsNotFound(err) {
			return CheckoutResult{}, nil
		}

		return CheckoutResult{}, derp.Wrap(err, location, "Loading Privilege")
	}

	// Revoke it
	if err := service.privilegeService.Delete(session, &privilege, "Revoked: Stripe payment failed"); err != nil {
		return CheckoutResult{}, derp.Wrap(err, location, "Revoking Privilege", privilege.PrivilegeID)
	}

	// No soup for you
	return CheckoutResult{Status: CheckoutStatusRevoked, Privilege: privilege}, nil
}
