package stripeapi

import (
	"net/url"

	"github.com/benpate/derp"
	"github.com/benpate/remote"
	"github.com/benpate/remote/options"
	"github.com/stripe/stripe-go/v78"
)

// Account loads a connected Account record from the Stripe API
// https://docs.stripe.com/api/accounts/retrieve
func Account(restrictedKey string, accountID string) (stripe.Account, error) {

	const location = "tools.stripeapi.Account"

	account := stripe.Account{}
	txn := remote.Get("https://api.stripe.com/v1/accounts/" + url.PathEscape(accountID)).
		With(options.BearerAuth(restrictedKey)).
		With(APIVersion()).
		Result(&account)

	if err := txn.Send(); err != nil {
		return stripe.Account{}, derp.Wrap(err, location, "Loading account from Stripe", derp.WithInternal())
	}

	return account, nil
}

// AccountCreate creates a connected Account whose onboarding Stripe collects.  Stripe answers a repeated
// idempotencyKey with the first account it created, so a retry never makes a second one.
// https://docs.stripe.com/api/accounts/create
func AccountCreate(restrictedKey string, idempotencyKey string) (stripe.Account, error) {

	const location = "tools.stripeapi.AccountCreate"

	account := stripe.Account{}
	txn := remote.Post("https://api.stripe.com/v1/accounts").
		Form("controller[fees][payer]", "account").           // Merchant is responsible for fees
		Form("controller[losses][payments]", "stripe").       // Stripe is responsible for losses from this Merchant
		Form("controller[requirement_collection]", "stripe"). // Stripe is responsible for collecting requirements
		Header("Idempotency-Key", idempotencyKey).
		With(options.BearerAuth(restrictedKey)).
		With(APIVersion()).
		Result(&account)

	if err := txn.Send(); err != nil {
		return stripe.Account{}, derp.Wrap(err, location, "Creating account on Stripe", derp.WithInternal())
	}

	return account, nil
}

// AccountIsReady returns TRUE if the account has finished onboarding and can take payments
func AccountIsReady(account stripe.Account) bool {
	return account.DetailsSubmitted && account.ChargesEnabled
}

// AccountLinkCreate creates a single-use link to Stripe's onboarding pages for a connected Account
// https://docs.stripe.com/api/account_links/create
func AccountLinkCreate(restrictedKey string, accountID string, refreshURL string, returnURL string) (stripe.AccountLink, error) {

	const location = "tools.stripeapi.AccountLinkCreate"

	accountLink := stripe.AccountLink{}
	txn := remote.Post("https://api.stripe.com/v1/account_links").
		Form("account", accountID).
		Form("refresh_url", refreshURL).
		Form("return_url", returnURL).
		Form("type", "account_onboarding").
		With(options.BearerAuth(restrictedKey)).
		With(APIVersion()).
		Result(&accountLink)

	if err := txn.Send(); err != nil {
		return stripe.AccountLink{}, derp.Wrap(err, location, "Creating account link on Stripe", derp.WithInternal())
	}

	return accountLink, nil
}
