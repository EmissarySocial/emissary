package stripeapi

import (
	"strings"

	"github.com/benpate/derp"
	"github.com/benpate/remote"
	"github.com/benpate/remote/options"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stripe/stripe-go/v78"
)

// CheckoutSession retrieves a Checkout Session from the Stripe API, with its customer, subscription,
// and line items expanded.
// https://docs.stripe.com/api/checkout/sessions/object
func CheckoutSession(restrictedKey string, connectedAccountID string, sessionID string) (stripe.CheckoutSession, error) {

	const location = "tools.stripeapi.CheckoutSession"

	// RULE: The ID becomes a URL path segment, so refuse anything but a checkout session ID
	if !IsCheckoutSessionID(sessionID) {
		return stripe.CheckoutSession{}, derp.BadRequest(location, "Invalid checkout session ID")
	}

	// Build a transaction to retrieve the Stripe Checkout session
	checkoutSession := stripe.CheckoutSession{}
	txn := remote.Get("https://api.stripe.com/v1/checkout/sessions/"+sessionID).
		With(options.BearerAuth(restrictedKey)).
		With(APIVersion()).
		With(ConnectedAccount(connectedAccountID)).
		Query("expand[]", "customer").
		Query("expand[]", "line_items").
		Query("expand[]", "line_items.data.price.product").
		Query("expand[]", "subscription").
		Result(&checkoutSession)

	// Send the transaction
	if err := txn.Send(); err != nil {
		return stripe.CheckoutSession{}, derp.Wrap(err, location, "Connecting to Stripe API", derp.WithInternal())
	}

	// Success
	return checkoutSession, nil
}

// IsCheckoutSessionID returns TRUE if value has the shape of a Stripe Checkout Session ID
func IsCheckoutSessionID(value string) bool {

	suffix, hasPrefix := strings.CutPrefix(value, "cs_")

	if !hasPrefix || (suffix == "") {
		return false
	}

	for _, character := range suffix {

		switch {
		case (character >= 'a') && (character <= 'z'):
		case (character >= 'A') && (character <= 'Z'):
		case (character >= '0') && (character <= '9'):
		case character == '_':
		default:
			return false
		}
	}

	return true
}

// CheckoutSessionIsPaid returns TRUE if a Checkout Session is complete and its payment has cleared,
// or needed no payment at all
func CheckoutSessionIsPaid(checkoutSession stripe.CheckoutSession) bool {

	if checkoutSession.Status != stripe.CheckoutSessionStatusComplete {
		return false
	}

	switch checkoutSession.PaymentStatus {

	case stripe.CheckoutSessionPaymentStatusPaid,
		stripe.CheckoutSessionPaymentStatusNoPaymentRequired:
		return true
	}

	return false
}

// CheckoutSessionLineItem returns the line item of a Checkout Session that sells priceID, and FALSE
// if it sells nothing at that price
func CheckoutSessionLineItem(checkoutSession stripe.CheckoutSession, priceID string) (*stripe.LineItem, bool) {

	// RULE: An empty price matches nothing
	if priceID == "" {
		return nil, false
	}

	// NPE Checks
	if (checkoutSession.LineItems == nil) || (checkoutSession.LineItems.Data == nil) {
		return nil, false
	}

	for _, lineItem := range checkoutSession.LineItems.Data {

		// NPE Checks
		if (lineItem == nil) || (lineItem.Price == nil) {
			continue
		}

		if lineItem.Price.ID == priceID {
			return lineItem, true
		}
	}

	// Not on the receipt
	return nil, false
}

// CheckoutSessionProductIDs safely retrieves a slice of product IDs from Stripe Checkout Session.
func CheckoutSessionProductIDs(checkoutSession stripe.CheckoutSession) sliceof.String {

	// NPE Checks
	if checkoutSession.LineItems == nil || checkoutSession.LineItems.Data == nil {
		return sliceof.NewString()
	}

	result := sliceof.NewString()

	// Collect the product IDs from the line items
	for _, lineItem := range checkoutSession.LineItems.Data {

		// NPE Checks
		if lineItem == nil || lineItem.Price == nil || lineItem.Price.Product == nil {
			continue
		}

		// Append the product ID to the result
		result = append(result, lineItem.Price.Product.ID)
	}

	// Done.
	return result
}
