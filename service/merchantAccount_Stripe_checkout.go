package service

import (
	"encoding/json"
	"net/url"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/random"
	"github.com/EmissarySocial/emissary/tools/stripeapi"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/remote"
	"github.com/benpate/remote/options"
	"github.com/benpate/rosetta/mapof"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stripe/stripe-go/v78"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// stripeCheckoutMetadataMerchantAccountID names the Checkout Session metadata key that holds the MerchantAccountID
const stripeCheckoutMetadataMerchantAccountID = "merchantAccountId"

// stripeCheckoutMetadataProductID names the Checkout Session metadata key that holds the ProductID
const stripeCheckoutMetadataProductID = "productId"

// stripe_getCheckoutURL generates a URL where users can purchase a product from Stripe.
func (service *MerchantAccount) stripe_getCheckoutURL(merchantAccount *model.MerchantAccount, product *model.Product, returnURL string, customerEmail string) (string, error) {

	const location = "service.MerchantAccount.stripe_getCheckoutURL"
	restrictedKey, err := service.stripe_getRestrictedKey(merchantAccount)

	if err != nil {
		return "", derp.Wrap(err, location, "Retrieving restricted key")
	}

	connectedAccountID := service.stripe_getConnectedAccountID(merchantAccount)

	// Load the Price/Prooduct from the Stripe API
	price, err := stripeapi.Price(restrictedKey, connectedAccountID, product.RemoteID)

	if err != nil {
		return "", derp.Wrap(err, location, "Retrieving price from Stripe")
	}

	// Send checkout session to the Stripe API
	checkoutResult := mapof.NewAny()
	transactionID, err := random.GenerateString(32)

	if err != nil {
		return "", derp.Wrap(err, location, "Generating transaction ID")
	}

	// Wrap the parameters in a JWT token
	claims := jwt.MapClaims{
		"iat":           time.Now().Unix(),
		"productId":     product.ProductID.Hex(),
		"transactionId": transactionID,
	}

	// If the merchant account is in live mode, set the expiration to 1 hour (but not for dev/test)
	if merchantAccount.LiveMode {
		claims["exp"] = time.Now().Add(time.Hour * 1).Unix()
	}

	// Create and sign the JWT token
	token, err := service.jwtService.NewToken(claims)

	if err != nil {
		return "", derp.Wrap(err, location, "Generating JWT token")
	}

	// Create a new Stripe Checkout Session
	successURL := service.host + "/.checkout/response?checkoutSessionId={CHECKOUT_SESSION_ID}&return=" + url.QueryEscape(returnURL) + "&jwt=" + token
	checkoutMode := service.stripe_checkoutMode(price)

	txn := remote.Post("https://api.stripe.com/v1/checkout/sessions").
		With(options.BearerAuth(restrictedKey)).
		With(stripeapi.ConnectedAccount(connectedAccountID)).
		ContentType("application/x-www-form-urlencoded").
		Form("mode", checkoutMode).
		Form("line_items[0][price]", price.ID).
		Form("line_items[0][quantity]", "1").
		Form("ui_mode", "hosted").
		Form("client_reference_id", transactionID).
		Form("metadata["+stripeCheckoutMetadataMerchantAccountID+"]", merchantAccount.MerchantAccountID.Hex()).
		Form("metadata["+stripeCheckoutMetadataProductID+"]", product.ProductID.Hex()).
		Form("cancel_url", returnURL).
		Form("success_url", successURL).
		Result(&checkoutResult)

	// RULE: If the buyer is already signed in, then lock the checkout email to their verified address.
	// Stripe prefills this value and prevents the buyer from editing it in the hosted Checkout UI, so
	// a signed-in guest cannot purchase under a different email.
	if customerEmail != "" {
		txn.Form("customer_email", customerEmail)
	}

	// If this is a single payment (not a subscription), then we need to create a customer
	if checkoutMode == "payment" {
		txn.Form("customer_creation", "always")
	}

	// Send the transaction to Stripe
	if err := txn.Send(); err != nil {
		return "", derp.Wrap(err, location, "Connecting to Stripe API")
	}

	// Return the URL to the caller
	return checkoutResult.GetString("url"), nil
}

// stripe_parseCheckoutResponse verifies a buyer's return from Stripe Checkout, and grants the Privilege
// that it paid for once the payment has cleared
func (service *MerchantAccount) stripe_parseCheckoutResponse(session data.Session, merchantAccount *model.MerchantAccount, product *model.Product, transactionID string, queryParams url.Values) (CheckoutResult, error) {

	const location = "service.MerchantAccount.stripe_parseCheckoutResponse"

	// Load the Checkout Session that Stripe named in the return URL.  Stripe fills in this ID, so it
	// is not signed; the transaction ID below ties it to the signed JWT.
	checkoutSession, err := service.stripe_loadCheckoutSession(merchantAccount, queryParams.Get("checkoutSessionId"))

	if err != nil {
		return CheckoutResult{}, derp.Wrap(err, location, "Loading checkout session from Stripe")
	}

	// RULE: The Checkout Session must be the one this server started, as named in the signed JWT
	if (transactionID == "") || (checkoutSession.ClientReferenceID != transactionID) {
		return CheckoutResult{}, derp.BadRequest(location, "Invalid Transaction ID", "The transaction ID does not match the checkout session")
	}

	// Grant the Privilege, if the payment has cleared
	result, err := service.stripe_fulfillCheckoutSession(session, merchantAccount, product, checkoutSession)

	if err != nil {
		return CheckoutResult{}, derp.Wrap(err, location, "Fulfilling checkout session")
	}

	// Success.
	return result, nil
}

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

// stripe_loadCheckoutSession loads a Checkout Session from a MerchantAccount's connected Stripe account
func (service *MerchantAccount) stripe_loadCheckoutSession(merchantAccount *model.MerchantAccount, checkoutSessionID string) (stripe.CheckoutSession, error) {

	const location = "service.MerchantAccount.stripe_loadCheckoutSession"

	// Get API Keys from the vault
	restrictedKey, err := service.stripe_getRestrictedKey(merchantAccount)

	if err != nil {
		return stripe.CheckoutSession{}, derp.Wrap(err, location, "Retrieving API keys", merchantAccount.MerchantAccountID)
	}

	connectedAccountID := service.stripe_getConnectedAccountID(merchantAccount)

	// Load the Checkout Session from the Stripe API
	checkoutSession, err := stripeapi.CheckoutSession(restrictedKey, connectedAccountID, checkoutSessionID)

	if err != nil {
		return stripe.CheckoutSession{}, derp.Wrap(err, location, "Loading checkout session", merchantAccount.MerchantAccountID)
	}

	// Success.
	return checkoutSession, nil
}

// stripe_fulfillCheckoutSession grants the Privilege that a paid Checkout Session bought, once.  A purchase
// that was granted before is returned as it is, even one that has since been revoked.
func (service *MerchantAccount) stripe_fulfillCheckoutSession(session data.Session, merchantAccount *model.MerchantAccount, product *model.Product, checkoutSession stripe.CheckoutSession) (CheckoutResult, error) {

	const location = "service.MerchantAccount.stripe_fulfillCheckoutSession"

	// RULE: The Checkout Session must sell this Product
	lineItem, found := stripeapi.CheckoutSessionLineItem(checkoutSession, product.RemoteID)

	if !found {
		return CheckoutResult{}, derp.BadRequest(location, "Checkout session does not sell this Product", product.ProductID)
	}

	// RULE: The buyer must have finished checkout
	if checkoutSession.Status != stripe.CheckoutSessionStatusComplete {
		return CheckoutResult{}, derp.BadRequest(location, "Checkout session is not complete", product.ProductID)
	}

	// RULE: Grant nothing until the payment clears.  The webhook grants an asynchronous payment later.
	if !stripeapi.CheckoutSessionIsPaid(checkoutSession) {
		return CheckoutResult{Status: CheckoutStatusPending}, nil
	}

	// RULE: Customer details must be present
	if (checkoutSession.CustomerDetails == nil) || (checkoutSession.Customer == nil) {
		return CheckoutResult{}, derp.BadRequest(location, "Invalid Checkout Session", "The checkout session does not contain customer details")
	}

	// RULE: A purchase is granted once.  Return one that was granted (or revoked) before, as it is.
	remotePurchaseID := stripe_remotePurchaseID(checkoutSession)
	existing := model.NewPrivilege()
	err := service.privilegeService.LoadByRemotePurchaseIDWithDeleted(session, remotePurchaseID, &existing)

	if err == nil {
		return existingCheckoutResult(existing), nil
	}

	if !derp.IsNotFound(err) {
		return CheckoutResult{}, derp.Wrap(err, location, "Loading earlier Privilege")
	}

	// RULE: A subscription must still be active when it is first granted
	if checkoutSession.Subscription != nil {
		if !stripeapi.SubscriptionIsActive(*checkoutSession.Subscription) {
			return CheckoutResult{}, derp.BadRequest(location, "Subscription is not active", product.ProductID)
		}
	}

	// Load or create the Identity for the email address that the buyer gave Stripe
	identity, err := service.identityService.LoadOrCreate(
		session,
		checkoutSession.CustomerDetails.Name,
		model.IdentifierTypeEmail,
		checkoutSession.CustomerDetails.Email,
	)

	if err != nil {
		return CheckoutResult{}, derp.Wrap(err, location, "Saving Identity")
	}

	// Populate a new Privilege record for the Identity
	privilege := model.NewPrivilege()
	privilege.IdentityID = identity.IdentityID
	privilege.ProductID = product.ProductID
	privilege.Name = stripe_lineItemName(lineItem, product)
	privilege.PriceDescription = service.stripe_priceLabel(*lineItem.Price)
	privilege.RecurringType = service.stripe_recurringType(*lineItem.Price)
	privilege.UserID = merchantAccount.UserID
	privilege.MerchantAccountID = merchantAccount.MerchantAccountID
	privilege.RemotePersonID = checkoutSession.Customer.ID
	privilege.RemoteProductID = product.RemoteID
	privilege.RemotePurchaseID = remotePurchaseID
	privilege.IdentifierType = model.IdentifierTypeEmail
	privilege.IdentifierValue = identity.EmailAddress
	privilege.IsVisible = true

	// Save the Privilege.  idx_Privilege_RemotePurchase_Unique refuses a second one for this purchase,
	// so a server that loses the race returns the winner's.
	if err := service.privilegeService.Save(session, &privilege, "Created via Stripe Checkout"); err != nil {

		if !derp.IsConflict(err) {
			return CheckoutResult{}, derp.Wrap(err, location, "Saving Privilege", privilege.PrivilegeID)
		}

		winner := model.NewPrivilege()

		if err := service.privilegeService.LoadByRemotePurchaseID(session, remotePurchaseID, &winner); err != nil {
			return CheckoutResult{}, derp.Wrap(err, location, "Loading the Privilege another server granted")
		}

		return CheckoutResult{Status: CheckoutStatusExisting, Privilege: winner}, nil
	}

	// Success.
	return CheckoutResult{Status: CheckoutStatusGranted, Privilege: privilege}, nil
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

// stripe_remotePurchaseID returns the ID that a Privilege bought in this Checkout Session records:
// the subscription's ID for a subscription, or the session's own ID for a one-time payment
func stripe_remotePurchaseID(checkoutSession stripe.CheckoutSession) string {

	if checkoutSession.Subscription != nil {
		return checkoutSession.Subscription.ID
	}

	return checkoutSession.ID
}

// stripe_lineItemName returns the name of the product sold on a line item, falling back to the
// local Product's name when Stripe did not expand it
func stripe_lineItemName(lineItem *stripe.LineItem, product *model.Product) string {

	if lineItem.Price.Product == nil {
		return product.Name
	}

	if lineItem.Price.Product.Name == "" {
		return product.Name
	}

	return lineItem.Price.Product.Name
}

// existingCheckoutResult reports a Privilege that an earlier call granted
func existingCheckoutResult(privilege model.Privilege) CheckoutResult {

	if privilege.IsDeleted() {
		return CheckoutResult{Status: CheckoutStatusRevoked, Privilege: privilege}
	}

	return CheckoutResult{Status: CheckoutStatusExisting, Privilege: privilege}
}

// stripe_CancelPrivilege cancels a purchased Privilege through the Stripe API
func (service *MerchantAccount) stripe_CancelPrivilege(merchantAccount *model.MerchantAccount, privilege *model.Privilege) error {

	const location = "service.MerchantAccount.stripe_CancelPrivilege"

	// Get API Keys from the vault
	restrictedKey, err := service.stripe_getRestrictedKey(merchantAccount)

	if err != nil {
		return derp.Wrap(err, location, "Retrieving API keys")
	}

	connectedAccountID := service.stripe_getConnectedAccountID(merchantAccount)

	// Call the Stripe API to cancel the subscription
	if err := stripeapi.SubscriptionCancel(restrictedKey, connectedAccountID, privilege.RemotePurchaseID); err != nil {
		return derp.Wrap(err, location, "Canceling subscription")
	}

	// Success.
	return nil
}
