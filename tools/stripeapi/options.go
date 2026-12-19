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
