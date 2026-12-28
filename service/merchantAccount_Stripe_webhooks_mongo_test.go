package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v78"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Stripe Checkout Webhook (BUG-003345)
 *
 * The webhook acts only on a session this server created, for a
 * Product that the sending Stripe account sells, and revokes a grant
 * only when Stripe reports the payment as unpaid.
 ******************************************/

// TestStripeRevoke confirms a failed payment revokes what was granted for it, and that a session Stripe
// reports as paid is never revoked
func TestStripeRevoke(t *testing.T) {

	fixture := newCheckoutFixture(t)
	service, session := fixture.server(t)

	checkoutSession := paidCheckoutSession("cs_test_1", "price_1")

	granted, err := service.stripe_fulfillCheckoutSession(session, &fixture.merchantAccount, &fixture.product, checkoutSession)
	require.NoError(t, err)

	// A paid session is left alone, whatever the event said
	result, err := service.stripe_revokeCheckoutSession(session, checkoutSession)
	require.NoError(t, err)
	require.Empty(t, result.Status)
	require.Equal(t, int64(1), fixture.livePrivileges(t, "cs_test_1"))

	// An unpaid one is revoked
	checkoutSession.PaymentStatus = stripe.CheckoutSessionPaymentStatusUnpaid

	result, err = service.stripe_revokeCheckoutSession(session, checkoutSession)
	require.NoError(t, err)
	require.Equal(t, CheckoutStatusRevoked, result.Status)
	require.Equal(t, granted.Privilege.PrivilegeID, result.Privilege.PrivilegeID)
	require.Zero(t, fixture.livePrivileges(t, "cs_test_1"))

	// And revoking it again finds nothing to do
	result, err = service.stripe_revokeCheckoutSession(session, checkoutSession)
	require.NoError(t, err)
	require.Empty(t, result.Status)
}

// TestStripeLoadCheckoutMetadata confirms the webhook acts only on a session that this server created,
// for a Product that the sending Stripe account's MerchantAccount sells
func TestStripeLoadCheckoutMetadata(t *testing.T) {

	fixture := newCheckoutFixture(t)
	service, session := fixture.server(t)

	// A Product that another MerchantAccount sells
	otherProduct := model.NewProduct()
	otherProduct.MerchantAccountID = primitive.NewObjectID()
	otherProduct.RemoteID = "price_1"
	require.NoError(t, session.Collection("Product").Save(&otherProduct, "Stored for test"))

	metadata := func(merchantAccountID string, productID string) map[string]string {
		return map[string]string{
			stripeCheckoutMetadataMerchantAccountID: merchantAccountID,
			stripeCheckoutMetadataProductID:         productID,
		}
	}

	merchantAccountID := fixture.merchantAccount.MerchantAccountID.Hex()
	productID := fixture.product.ProductID.Hex()

	t.Run("Found", func(t *testing.T) {
		merchantAccount, product, err := service.stripe_loadCheckoutMetadata(session, metadata(merchantAccountID, productID), "acct_1")
		require.NoError(t, err)
		require.Equal(t, fixture.merchantAccount.MerchantAccountID, merchantAccount.MerchantAccountID)
		require.Equal(t, fixture.product.ProductID, product.ProductID)
	})

	refusals := map[string]struct {
		metadata  map[string]string
		accountID string
	}{
		"NoMetadata":          {nil, "acct_1"},
		"BadMerchantAccount":  {metadata("not-an-id", productID), "acct_1"},
		"BadProduct":          {metadata(merchantAccountID, "not-an-id"), "acct_1"},
		"UnknownMerchant":     {metadata(primitive.NewObjectID().Hex(), productID), "acct_1"},
		"UnknownProduct":      {metadata(merchantAccountID, primitive.NewObjectID().Hex()), "acct_1"},
		"OtherAccount":        {metadata(merchantAccountID, productID), "acct_other"},
		"PlatformAccount":     {metadata(merchantAccountID, productID), ""},
		"OtherMerchantsGoods": {metadata(merchantAccountID, otherProduct.ProductID.Hex()), "acct_1"},
	}

	for name, refusal := range refusals {
		t.Run(name, func(t *testing.T) {
			_, _, err := service.stripe_loadCheckoutMetadata(session, refusal.metadata, refusal.accountID)
			require.True(t, derp.IsNotFound(err), "got %v", err)
		})
	}
}

// TestReceiveStripeCheckoutEvent_IgnoresOtherEvents confirms an event that does not concern a payment
// changes nothing, and that a payment event without data is refused before Stripe is called
func TestReceiveStripeCheckoutEvent_IgnoresOtherEvents(t *testing.T) {

	fixture := newCheckoutFixture(t)
	service, session := fixture.server(t)

	result, err := service.ReceiveStripeCheckoutEvent(session, stripe.Event{Type: stripe.EventTypeCheckoutSessionExpired})
	require.NoError(t, err)
	require.Empty(t, result.Status)

	_, err = service.ReceiveStripeCheckoutEvent(session, stripe.Event{Type: stripe.EventTypeCheckoutSessionCompleted})
	require.Equal(t, 400, derp.ErrorCode(err))

	_, err = service.ReceiveStripeCheckoutEvent(session, stripe.Event{
		Type: stripe.EventTypeCheckoutSessionCompleted,
		Data: &stripe.EventData{Raw: []byte(`{"id":"cs_test_1","metadata":{}}`)},
	})
	require.True(t, derp.IsNotFound(err), "a session this server did not create is ignored")
}
