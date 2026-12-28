package stripeapi

import (
	"github.com/benpate/remote"
	"github.com/stripe/stripe-go/v78"
)

// APIVersion returns a remote.Option that asks Stripe to answer in the API version whose structs
// this package decodes into
func APIVersion() remote.Option {

	return remote.Option{

		BeforeRequest: func(txn *remote.Transaction) error {
			txn.Header("Stripe-Version", stripe.APIVersion)
			return nil
		},
	}
}

// apiVersionV2 is the Stripe API version that every Accounts v2 call asks for.  stripe-go v78's version
// predates Accounts v2, and the v2 namespace refuses a request that names no version.
const apiVersionV2 = "2026-12-16.endive"

// APIVersionV2 returns a remote.Option that asks Stripe to answer a /v2 request in the version this package decodes
func APIVersionV2() remote.Option {

	return remote.Option{

		BeforeRequest: func(txn *remote.Transaction) error {
			txn.Header("Stripe-Version", apiVersionV2)
			return nil
		},
	}
}

// ConnectedAccount returns a remote.Option that signs a request on behalf of a connected Stripe account
func ConnectedAccount(connectedAccountID string) remote.Option {

	return remote.Option{

		BeforeRequest: func(txn *remote.Transaction) error {
			if connectedAccountID != "" {
				txn.Header("Stripe-Account", connectedAccountID)
			}
			return nil
		},
	}
}
