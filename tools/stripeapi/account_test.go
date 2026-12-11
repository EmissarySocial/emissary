package stripeapi

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v78"
)

// TestAccountIsReady confirms that an account is ready only once Stripe has its details and lets it charge
func TestAccountIsReady(t *testing.T) {

	require.False(t, AccountIsReady(stripe.Account{}))
	require.False(t, AccountIsReady(stripe.Account{DetailsSubmitted: true}), "submitted, but not yet allowed to charge")
	require.False(t, AccountIsReady(stripe.Account{ChargesEnabled: true}), "allowed to charge, but onboarding unfinished")
	require.True(t, AccountIsReady(stripe.Account{DetailsSubmitted: true, ChargesEnabled: true}))
}
