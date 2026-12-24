package service

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/stripeapi"
	"github.com/benpate/derp"
	"github.com/benpate/remote"
	"github.com/benpate/remote/options"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/uri"
	"github.com/stripe/stripe-go/v78"
)

// stripe_Connect ensures that the Stripe webhook is configured for this MerchantAccount
//
//lint:ignore U1000 the direct Stripe provider is dormant, not deleted; see service/AGENTS.md
func (service *MerchantAccount) stripe_Connect(merchantAccount *model.MerchantAccount) error {

	const location = "service.MerchantAccount.stripe_Connect"

	// RULE: Cannot set webhooks for local domains
	if uri.IsLocalHostname(service.host) {
		return nil
	}

	// RULE: If we already have a webhook for this MerchantAccount, then don't add another one.
	if merchantAccount.Plaintext.GetString("webhook") != "" {
		return nil
	}

	// Get API Keys from the vault
	restrictedKey, err := service.stripe_getRestrictedKey(merchantAccount)

	if err != nil {
		return derp.Wrap(err, location, "Retrieving API keys")
	}

	connectedAccountID := service.stripe_getConnectedAccountID(merchantAccount)
	endpoint := service.host + "/.checkout/webhook?merchantAccountId=" + merchantAccount.MerchantAccountID.Hex()

	// Configure a new Webhook in the Stripe API
	webhookResult := mapof.NewAny()
	txn := remote.Post("https://api.stripe.com/v1/webhook_endpoints").
		With(options.BearerAuth(restrictedKey)).
		With(stripeapi.APIVersion()).
		With(stripeapi.ConnectedAccount(connectedAccountID)).
		Query("url", endpoint).
		Query("description", uri.Hostname(service.host)+" supscription updates").
		Query("api_version", stripe.APIVersion).
		Query("enabled_events[]", "checkout.session.completed").
		Query("enabled_events[]", "customer.product.created").
		Query("enabled_events[]", "customer.product.deleted").
		Query("enabled_events[]", "customer.product.paused").
		Query("enabled_events[]", "customer.product.resumed").
		Query("enabled_events[]", "customer.product.updated").
		Result(&webhookResult)

	if err := txn.Send(); err != nil {
		return derp.Wrap(err, location, "Connecting to Stripe API")
	}

	// Save the webhook data into the MerchantAccount
	merchantAccount.Plaintext.SetString("webhook", webhookResult.GetString("id"))
	merchantAccount.Vault.SetString("webhookSecret", webhookResult.GetString("secret"))

	// Success!
	return nil
}
