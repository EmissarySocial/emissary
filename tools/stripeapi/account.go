package stripeapi

import (
	"net/url"

	"github.com/benpate/remote"
	"github.com/benpate/remote/options"
	"github.com/stripe/stripe-go/v78"
)

// Account loads a connected Account record from the Stripe API.  An account created through Accounts v2
// answers here too, in the v1 shape.
// https://docs.stripe.com/api/accounts/retrieve
func Account(restrictedKey string, accountID string) (stripe.Account, error) {
	return production.account(restrictedKey, accountID)
}

// AccountCreate creates a connected Account through Accounts v1, whose onboarding Stripe collects.  Stripe
// answers a repeated idempotencyKey with its first answer, even a refusal, for at least a day.
// https://docs.stripe.com/api/accounts/create
func AccountCreate(restrictedKey string, idempotencyKey string) (stripe.Account, error) {
	return production.accountCreate(restrictedKey, idempotencyKey)
}

// AccountCreateV2 creates a connected Account through Accounts v2 and returns its ID.  Stripe answers a
// repeated idempotencyKey with the account it created, and runs a refused request again.
// https://docs.stripe.com/api/v2/core/accounts/create
func AccountCreateV2(restrictedKey string, idempotencyKey string) (string, error) {
	return production.accountCreateV2(restrictedKey, idempotencyKey)
}

// AccountIsReady returns TRUE if the account has finished onboarding and can take payments
func AccountIsReady(account stripe.Account) bool {
	return account.DetailsSubmitted && account.ChargesEnabled
}

// AccountLinkCreate creates a single-use link to Stripe's onboarding pages for an Accounts v1 connected Account
// https://docs.stripe.com/api/account_links/create
func AccountLinkCreate(restrictedKey string, accountID string, refreshURL string, returnURL string) (stripe.AccountLink, error) {
	return production.accountLinkCreate(restrictedKey, accountID, refreshURL, returnURL)
}

// AccountLinkCreateV2 returns a single-use URL to Stripe's onboarding pages for an Accounts v2 connected Account
// https://docs.stripe.com/api/v2/core/account-links/create
func AccountLinkCreateV2(restrictedKey string, accountID string, refreshURL string, returnURL string) (string, error) {
	return production.accountLinkCreateV2(restrictedKey, accountID, refreshURL, returnURL)
}

/******************************************
 * Requests
 ******************************************/

// account is Account, sent to this client's API root
func (client client) account(restrictedKey string, accountID string) (stripe.Account, error) {

	const location = "tools.stripeapi.account"

	account := stripe.Account{}
	failure := errorBody{}
	txn := remote.Get(client.endpoint("/v1/accounts/" + url.PathEscape(accountID))).
		AllowPrivateIPs(client.allowPrivateIPs).
		With(options.BearerAuth(restrictedKey)).
		With(APIVersion()).
		Result(&account).
		Error(&failure)

	if err := txn.Send(); err != nil {
		return stripe.Account{}, wrapError(err, failure, location, "Loading account from Stripe")
	}

	return account, nil
}

// accountCreate is AccountCreate, sent to this client's API root
func (client client) accountCreate(restrictedKey string, idempotencyKey string) (stripe.Account, error) {

	const location = "tools.stripeapi.accountCreate"

	account := stripe.Account{}
	failure := errorBody{}
	txn := remote.Post(client.endpoint("/v1/accounts")).
		AllowPrivateIPs(client.allowPrivateIPs).
		Form("controller[fees][payer]", "account").           // Merchant is responsible for fees
		Form("controller[losses][payments]", "stripe").       // Stripe is responsible for losses from this Merchant
		Form("controller[requirement_collection]", "stripe"). // Stripe is responsible for collecting requirements
		Header("Idempotency-Key", idempotencyKey).
		With(options.BearerAuth(restrictedKey)).
		With(APIVersion()).
		Result(&account).
		Error(&failure)

	if err := txn.Send(); err != nil {
		return stripe.Account{}, wrapError(err, failure, location, "Creating account on Stripe")
	}

	return account, nil
}

// accountCreateV2 is AccountCreateV2, sent to this client's API root
func (client client) accountCreateV2(restrictedKey string, idempotencyKey string) (string, error) {

	const location = "tools.stripeapi.accountCreateV2"

	// The same responsibilities as accountCreate.  Stripe works out who collects requirements from these.
	// https://docs.stripe.com/connect/accounts-v2/connected-account-configuration
	body := map[string]any{
		"dashboard": "full",
		"configuration": map[string]any{
			"merchant": map[string]any{
				"capabilities": map[string]any{
					"card_payments": map[string]any{"requested": true},
				},
			},
		},
		"defaults": map[string]any{
			"responsibilities": map[string]any{
				"fees_collector":   "stripe", // Merchant is responsible for fees
				"losses_collector": "stripe", // Stripe is responsible for losses from this Merchant
			},
		},
	}

	account := struct {
		ID string `json:"id"`
	}{}

	failure := errorBody{}
	txn := remote.Post(client.endpoint("/v2/core/accounts")).
		AllowPrivateIPs(client.allowPrivateIPs).
		JSON(body).
		Header("Idempotency-Key", idempotencyKey).
		With(options.BearerAuth(restrictedKey)).
		With(APIVersionV2()).
		Result(&account).
		Error(&failure)

	if err := txn.Send(); err != nil {
		return "", wrapError(err, failure, location, "Creating account on Stripe")
	}

	return account.ID, nil
}

// accountLinkCreate is AccountLinkCreate, sent to this client's API root
func (client client) accountLinkCreate(restrictedKey string, accountID string, refreshURL string, returnURL string) (stripe.AccountLink, error) {

	const location = "tools.stripeapi.accountLinkCreate"

	accountLink := stripe.AccountLink{}
	failure := errorBody{}
	txn := remote.Post(client.endpoint("/v1/account_links")).
		AllowPrivateIPs(client.allowPrivateIPs).
		Form("account", accountID).
		Form("refresh_url", refreshURL).
		Form("return_url", returnURL).
		Form("type", "account_onboarding").
		With(options.BearerAuth(restrictedKey)).
		With(APIVersion()).
		Result(&accountLink).
		Error(&failure)

	if err := txn.Send(); err != nil {
		return stripe.AccountLink{}, wrapError(err, failure, location, "Creating account link on Stripe")
	}

	return accountLink, nil
}

// accountLinkCreateV2 is AccountLinkCreateV2, sent to this client's API root
func (client client) accountLinkCreateV2(restrictedKey string, accountID string, refreshURL string, returnURL string) (string, error) {

	const location = "tools.stripeapi.accountLinkCreateV2"

	body := map[string]any{
		"account": accountID,
		"use_case": map[string]any{
			"type": "account_onboarding",
			"account_onboarding": map[string]any{
				"refresh_url": refreshURL,
				"return_url":  returnURL,
			},
		},
	}

	accountLink := struct {
		URL string `json:"url"`
	}{}

	failure := errorBody{}
	txn := remote.Post(client.endpoint("/v2/core/account_links")).
		AllowPrivateIPs(client.allowPrivateIPs).
		JSON(body).
		With(options.BearerAuth(restrictedKey)).
		With(APIVersionV2()).
		Result(&accountLink).
		Error(&failure)

	if err := txn.Send(); err != nil {
		return "", wrapError(err, failure, location, "Creating account link on Stripe")
	}

	return accountLink.URL, nil
}
