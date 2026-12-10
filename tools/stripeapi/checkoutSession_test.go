package stripeapi

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v78"
)

// TestIsCheckoutSessionID confirms that only a "cs_" ID of letters, digits, and underscores is accepted
func TestIsCheckoutSessionID(t *testing.T) {

	accepted := []string{
		"cs_test_a1B2c3D4e5",
		"cs_live_a1B2c3D4e5",
		"cs_1",
	}

	refused := []string{
		"",
		"cs_",
		"cs",
		"sub_123",
		"cs_test/../../customers/cus_1",
		"cs_test%2F..",
		"cs_test?expand[]=customer",
		"cs_test#fragment",
		"cs_test a1",
		"cs_tést",
		"CS_test_1",
	}

	for _, value := range accepted {
		require.True(t, IsCheckoutSessionID(value), value)
	}

	for _, value := range refused {
		require.False(t, IsCheckoutSessionID(value), value)
	}
}

// TestCheckoutSession_RefusesABadID confirms that a malformed ID is refused before any request is sent
func TestCheckoutSession_RefusesABadID(t *testing.T) {

	_, err := CheckoutSession("rk_test_1", "acct_1", "cs_test/../../customers/cus_1")
	require.Error(t, err)
}

// TestCheckoutSessionIsPaid pins which combinations of session status and payment status count as paid
func TestCheckoutSessionIsPaid(t *testing.T) {

	testCases := []struct {
		name          string
		status        stripe.CheckoutSessionStatus
		paymentStatus stripe.CheckoutSessionPaymentStatus
		expected      bool
	}{
		{"complete and paid", stripe.CheckoutSessionStatusComplete, stripe.CheckoutSessionPaymentStatusPaid, true},
		{"complete and free", stripe.CheckoutSessionStatusComplete, stripe.CheckoutSessionPaymentStatusNoPaymentRequired, true},
		{"complete but unpaid", stripe.CheckoutSessionStatusComplete, stripe.CheckoutSessionPaymentStatusUnpaid, false},
		{"open but paid", stripe.CheckoutSessionStatusOpen, stripe.CheckoutSessionPaymentStatusPaid, false},
		{"open and unpaid", stripe.CheckoutSessionStatusOpen, stripe.CheckoutSessionPaymentStatusUnpaid, false},
		{"expired", stripe.CheckoutSessionStatusExpired, stripe.CheckoutSessionPaymentStatusUnpaid, false},
		{"empty", "", "", false},
		{"unknown payment status", stripe.CheckoutSessionStatusComplete, "processing", false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			checkoutSession := stripe.CheckoutSession{Status: testCase.status, PaymentStatus: testCase.paymentStatus}
			require.Equal(t, testCase.expected, CheckoutSessionIsPaid(checkoutSession))
		})
	}
}

// TestCheckoutSessionLineItem confirms that the line item is found by its price, and that a session
// with missing line items or prices finds nothing
func TestCheckoutSessionLineItem(t *testing.T) {

	wanted := &stripe.LineItem{ID: "li_2", Price: &stripe.Price{ID: "price_2"}}

	checkoutSession := stripe.CheckoutSession{
		LineItems: &stripe.LineItemList{
			Data: []*stripe.LineItem{
				nil,
				{ID: "li_0"},
				{ID: "li_1", Price: &stripe.Price{ID: "price_1"}},
				wanted,
			},
		},
	}

	lineItem, found := CheckoutSessionLineItem(checkoutSession, "price_2")
	require.True(t, found)
	require.Same(t, wanted, lineItem)

	_, found = CheckoutSessionLineItem(checkoutSession, "price_other")
	require.False(t, found)

	_, found = CheckoutSessionLineItem(checkoutSession, "")
	require.False(t, found, "an empty price matches nothing")

	_, found = CheckoutSessionLineItem(stripe.CheckoutSession{}, "price_2")
	require.False(t, found, "no line items")

	_, found = CheckoutSessionLineItem(stripe.CheckoutSession{LineItems: &stripe.LineItemList{}}, "price_2")
	require.False(t, found, "no line item data")
}
