package service

import (
	"net/url"
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/mailchimp"
	"github.com/benpate/derp"
	"github.com/benpate/uri"
	"github.com/rs/zerolog/log"
)

/******************************************
 * Mailchimp Audience Setup
 *
 * What Emissary installs inside the audience a User names: a webhook, to
 * hear about changes made at Mailchimp. It is create-if-missing, because
 * this runs again on every reconnect, and it removes any other webhook
 * addressed to this connection. See MAILING-LISTS.md 1.1.
 ******************************************/

// mailchimp_setup installs everything Emissary needs inside the audience this User chose
func (service *UserConnection) mailchimp_setup(client mailchimp.Client, userConnection *model.UserConnection, audience mailchimp.Audience) error {

	const location = "service.UserConnection.mailchimp_setup"

	audienceID := audience.ID

	// Record the audience. Its NAME is stored so that the settings page can show the User
	// which list they actually pasted the ID of -- the ID alone is unreadable, which is how
	// a wrong paste stays wrong.
	userConnection.Data.SetString(model.UserConnectionDataAudienceID, audienceID)
	userConnection.Data.SetString(model.UserConnectionDataAudienceName, audience.Name)

	// RULE: never ask Mailchimp to deliver to a local domain (D45). Nothing on the public
	// internet can reach one, so the install could only fail -- and on a development machine
	// that is the ordinary case. This is the ONE place a connection is READY with no webhook.
	if service.mailchimp_isLocalDomain() {
		log.Debug().Str("host", service.host).Msg("Mailchimp webhook not installed: local domain")
		userConnection.StateID.Set(model.UserConnectionStateReady)
		userConnection.StateMessage = ""
		return nil
	}

	// RULE: on a public domain the webhook is part of being set up (D47). A connection whose
	// webhook did not install is not READY, and the User sees why -- a silent half-connection
	// would push outward while every unsubscribe made at Mailchimp quietly never arrived.
	webhookID, err := service.mailchimp_setupWebhook(client, userConnection, audienceID)

	if err != nil {
		return derp.Wrap(err, location, "Unable to install a Mailchimp webhook")
	}

	// Set up, and ready to use (D39)
	userConnection.Data.SetString(model.UserConnectionDataWebhookID, webhookID)
	userConnection.StateID.Set(model.UserConnectionStateReady)
	userConnection.StateMessage = ""

	return nil
}

// mailchimp_setupWebhook returns the ID of the webhook that delivers this audience's events
// to Emissary, installing one if it is absent and removing any stray ones
func (service *UserConnection) mailchimp_setupWebhook(client mailchimp.Client, userConnection *model.UserConnection, audienceID string) (string, error) {

	const location = "service.UserConnection.mailchimp_setupWebhook"

	callbackURL, err := service.mailchimp_callbackURL(userConnection)

	if err != nil {
		return "", derp.Wrap(err, location, "Unable to build this connection's callback address")
	}

	webhooks, err := client.GetWebhooks(audienceID)

	if err != nil {
		return "", derp.Wrap(err, location, "Unable to read this audience's webhooks")
	}

	// RULE: list first, then create. This is the ONE call in setup that is not idempotent --
	// a second webhook on the same URL makes Mailchimp deliver every event twice, which is
	// two passes through Follower.Save per subscribe, forever, and nothing reports it.
	webhookID := ""
	strayIDs := make([]string, 0)

	for _, webhook := range webhooks {

		switch {

		case (webhookID == "") && (webhook.URL == callbackURL):
			webhookID = webhook.ID

		// A duplicate, or one carrying a secret this connection no longer holds (BUG-006213)
		case service.mailchimp_isOwnWebhook(userConnection, webhook):
			strayIDs = append(strayIDs, webhook.ID)
		}
	}

	// RULE: a stray that will not delete is reported, not returned, because the webhook that
	// matters is already in place. The next save or disconnect tries again.
	if err := mailchimp_deleteWebhooks(client, audienceID, strayIDs); err != nil {
		derp.Report(derp.Wrap(err, location, "Unable to remove a stray webhook", userConnection.UserConnectionID))
	}

	if webhookID != "" {
		return webhookID, nil
	}

	events := mailchimp.WebhookEvents{
		Subscribe:   true,
		Unsubscribe: true,
		UpEmail:     true,
	}

	// RULE: `user` and `admin`, never `api` (D12). Mailchimp fires webhooks for API-initiated
	// changes too, so registering `api` would echo every member Emissary adds straight back
	// at Emissary's own handler.
	sources := mailchimp.WebhookSources{
		User:  true,
		Admin: true,
	}

	webhook, err := client.CreateWebhook(audienceID, callbackURL, events, sources)

	if err != nil {
		return "", derp.Wrap(err, location, "Unable to install a webhook")
	}

	return webhook.ID, nil
}

// mailchimp_callbackURL returns the address Mailchimp delivers this connection's events to
func (service *UserConnection) mailchimp_callbackURL(userConnection *model.UserConnection) (string, error) {

	const location = "service.UserConnection.mailchimp_callbackURL"

	vault, err := service.DecryptVault(userConnection, model.UserConnectionVaultWebhookSecret)

	if err != nil {
		return "", derp.Wrap(err, location, "Unable to open your saved secrets")
	}

	secret := vault.GetString(model.UserConnectionVaultWebhookSecret)

	// RULE: refuse to install a webhook that nothing can authorize. An empty secret would
	// publish an unauthenticated callback address to a third party, and every delivery it
	// carried would be rejected anyway.
	if secret == "" {
		return "", derp.Internal(location, "Webhook secret has not been minted", userConnection.UserConnectionID)
	}

	// The secret rides in the query string because that is the only part of a Mailchimp
	// callback address we control (D25).
	return service.mailchimp_callbackPrefix(userConnection) + "secret=" + url.QueryEscape(secret), nil
}

// mailchimp_callbackPrefix returns the start of every callback address this connection has
// ever been given, whatever secret it carried
func (service *UserConnection) mailchimp_callbackPrefix(userConnection *model.UserConnection) string {
	return service.host + "/.mailchimp/webhook/" + userConnection.UserConnectionID.Hex() + "?"
}

// mailchimp_isOwnWebhook returns TRUE if the provided webhook delivers to this connection
func (service *UserConnection) mailchimp_isOwnWebhook(userConnection *model.UserConnection, webhook mailchimp.Webhook) bool {
	return strings.HasPrefix(webhook.URL, service.mailchimp_callbackPrefix(userConnection))
}

// mailchimp_removeWebhook deletes every webhook Emissary installed for this connection
func (service *UserConnection) mailchimp_removeWebhook(userConnection *model.UserConnection) error {

	const location = "service.UserConnection.mailchimp_removeWebhook"

	// RULE: no audience ID means setup never reached an audience (D39), so nothing could have
	// been installed under one, and there is no path to address a delete to anyway.
	if userConnection.Data.GetString(model.UserConnectionDataAudienceID) == "" {
		return nil
	}

	// RULE: a local domain never installs a webhook (D45), so only a stored ID can name one
	if service.mailchimp_isLocalDomain() && !userConnection.HasWebhook() {
		return nil
	}

	apiKey, err := service.mailchimp_apiKey(userConnection)

	if err != nil {
		return derp.Wrap(err, location, "Unable to read your saved Mailchimp API key")
	}

	client, err := mailchimp.New(apiKey, userConnection.Data.GetString(model.UserConnectionDataCenter))

	if err != nil {
		return derp.Wrap(err, location, "Unable to reach Mailchimp")
	}

	return service.mailchimp_removeWebhooks(client, userConnection)
}

// mailchimp_removeWebhooks deletes the stored webhook and every other one that delivers to
// this connection, including any whose ID was never saved (BUG-006213)
func (service *UserConnection) mailchimp_removeWebhooks(client mailchimp.Client, userConnection *model.UserConnection) error {

	const location = "service.UserConnection.mailchimp_removeWebhooks"

	audienceID := userConnection.Data.GetString(model.UserConnectionDataAudienceID)
	storedID := userConnection.Data.GetString(model.UserConnectionDataWebhookID)
	webhookIDs := make([]string, 0)

	// A local domain has nothing at Mailchimp to look for, beyond the stored ID
	if !service.mailchimp_isLocalDomain() {

		webhooks, err := client.GetWebhooks(audienceID)

		if err != nil {
			return derp.Wrap(err, location, "Unable to read this audience's webhooks", userConnection.UserConnectionID)
		}

		for _, webhook := range webhooks {
			if (webhook.ID != storedID) && service.mailchimp_isOwnWebhook(userConnection, webhook) {
				webhookIDs = append(webhookIDs, webhook.ID)
			}
		}
	}

	// DeleteWebhook treats a webhook that is already gone as success, which is what lets a
	// User who deleted it by hand still disconnect (D37).
	if storedID != "" {
		webhookIDs = append(webhookIDs, storedID)
	}

	if err := mailchimp_deleteWebhooks(client, audienceID, webhookIDs); err != nil {
		return derp.Wrap(err, location, "Unable to remove a webhook", userConnection.UserConnectionID)
	}

	return nil
}

// mailchimp_isLocalDomain returns TRUE if nothing on the public internet can reach this domain
func (service *UserConnection) mailchimp_isLocalDomain() bool {
	return uri.IsLocalHostname(uri.Hostname(service.host))
}

// mailchimp_deleteWebhooks tries to delete every provided webhook, and returns the first failure
func mailchimp_deleteWebhooks(client mailchimp.Client, audienceID string, webhookIDs []string) error {

	var result error

	for _, webhookID := range webhookIDs {
		if err := client.DeleteWebhook(audienceID, webhookID); (err != nil) && (result == nil) {
			result = err
		}
	}

	return result
}
