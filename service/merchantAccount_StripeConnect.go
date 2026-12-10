package service

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/stripeapi"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stripe/stripe-go/v78"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// stripeConnectAPI is the part of the Stripe API that onboards a Stripe Connect merchant.
// stripeConnectRemote is the only production implementation; tests supply a fake.
type stripeConnectAPI interface {
	Account(restrictedKey string, accountID string) (stripe.Account, error)
	AccountCreate(restrictedKey string, idempotencyKey string) (stripe.Account, error)
	AccountLinkCreate(restrictedKey string, accountID string, refreshURL string, returnURL string) (stripe.AccountLink, error)
}

// stripeConnectRemote calls the real Stripe API through tools/stripeapi
type stripeConnectRemote struct{}

// Account loads a connected Account from Stripe
func (stripeConnectRemote) Account(restrictedKey string, accountID string) (stripe.Account, error) {
	return stripeapi.Account(restrictedKey, accountID)
}

// AccountCreate creates a connected Account on Stripe
func (stripeConnectRemote) AccountCreate(restrictedKey string, idempotencyKey string) (stripe.Account, error) {
	return stripeapi.AccountCreate(restrictedKey, idempotencyKey)
}

// AccountLinkCreate creates a link to Stripe's onboarding pages
func (stripeConnectRemote) AccountLinkCreate(restrictedKey string, accountID string, refreshURL string, returnURL string) (stripe.AccountLink, error) {
	return stripeapi.AccountLinkCreate(restrictedKey, accountID, refreshURL, returnURL)
}

// stripeConnectPlatform is the domain's own Stripe Connect configuration, read from its Connection
type stripeConnectPlatform struct {
	restrictedKey string
	liveMode      bool
}

// stripeConnect_Connect refreshes a Stripe Connect account. Connect accounts use permanent keys, so there is nothing to do.
func (service *MerchantAccount) stripeConnect_Connect(_ *model.MerchantAccount) error {
	return nil
}

/******************************************
 * Onboarding
 ******************************************/

// BeginStripeConnect returns the URL that sends a User to Stripe's onboarding, resuming their unfinished
// Stripe Connect account when they have one. A zero merchantAccountID means "whichever one is unfinished".
func (service *MerchantAccount) BeginStripeConnect(session data.Session, userID primitive.ObjectID, merchantAccountID primitive.ObjectID) (string, error) {

	const location = "service.MerchantAccount.BeginStripeConnect"

	platform, err := service.stripeConnectPlatform(session)

	if err != nil {
		return "", derp.Wrap(err, location, "Loading Stripe Connect configuration")
	}

	return service.beginStripeConnect(session, stripeConnectRemote{}, platform, userID, merchantAccountID)
}

// beginStripeConnect is BeginStripeConnect, with the Stripe API and the domain's configuration supplied
func (service *MerchantAccount) beginStripeConnect(session data.Session, api stripeConnectAPI, platform stripeConnectPlatform, userID primitive.ObjectID, merchantAccountID primitive.ObjectID) (string, error) {

	const location = "service.MerchantAccount.beginStripeConnect"

	merchantAccount := model.NewMerchantAccount()

	if err := service.loadOrCreatePendingStripeConnect(session, platform, userID, merchantAccountID, &merchantAccount); err != nil {
		return "", derp.Wrap(err, location, "Loading unfinished Stripe Connect account", userID, merchantAccountID)
	}

	// RULE: An account that has finished onboarding has nowhere to resume, so send the User to their settings
	if !merchantAccount.IsPending() {
		return service.paymentSettingsURL(), nil
	}

	// RULE: The Stripe account is created after the record, so a failure here leaves a record to resume
	accountID := merchantAccount.Plaintext.GetString("accountId")

	if accountID == "" {

		// RULE: The record's ID is the idempotency key, so a retry from any server reaches the same Stripe account
		account, err := api.AccountCreate(platform.restrictedKey, "merchantAccount-"+merchantAccount.MerchantAccountID.Hex())

		if err != nil {
			return "", derp.Wrap(err, location, "Creating Stripe account", merchantAccount.MerchantAccountID)
		}

		accountID = account.ID
		merchantAccount.Plaintext.SetString("accountId", accountID)

		if err := service.Save(session, &merchantAccount, "Stripe account created"); err != nil {
			return "", derp.Wrap(err, location, "Saving Stripe account ID", merchantAccount.MerchantAccountID)
		}
	}

	// Stripe's links are single-use, so each visit gets a new one
	accountLink, err := api.AccountLinkCreate(
		platform.restrictedKey,
		accountID,
		service.host+"/.stripe-connect/connect?merchantAccountId="+merchantAccount.MerchantAccountID.Hex(),
		service.host+"/.stripe-connect/return?merchantAccountId="+merchantAccount.MerchantAccountID.Hex(),
	)

	if err != nil {
		return "", derp.Wrap(err, location, "Creating Stripe account link", merchantAccount.MerchantAccountID)
	}

	return accountLink.URL, nil
}

// loadOrCreatePendingStripeConnect loads the User's unfinished Stripe Connect account, or creates one when they have none
func (service *MerchantAccount) loadOrCreatePendingStripeConnect(session data.Session, platform stripeConnectPlatform, userID primitive.ObjectID, merchantAccountID primitive.ObjectID, merchantAccount *model.MerchantAccount) error {

	const location = "service.MerchantAccount.loadOrCreatePendingStripeConnect"

	// RULE: Require a valid UserID
	if userID.IsZero() {
		return derp.Validation("UserID cannot be zero")
	}

	// A link back from Stripe names the account it was made for
	if !merchantAccountID.IsZero() {

		if err := service.LoadByUserAndID(session, userID, merchantAccountID, merchantAccount); err != nil {
			return derp.Wrap(err, location, "Loading named MerchantAccount", merchantAccountID)
		}

		if merchantAccount.Type != model.ConnectionProviderStripeConnect {
			return derp.BadRequest(location, "MerchantAccount is not a Stripe Connect account", merchantAccountID)
		}

		return nil
	}

	// Otherwise, resume the User's unfinished account if there is one
	err := service.Load(session, pendingStripeConnectCriteria(userID), merchantAccount)

	if err == nil {
		return nil
	}

	if !derp.IsNotFound(err) {
		return derp.Wrap(err, location, "Loading unfinished MerchantAccount", userID)
	}

	// None found, so make one
	merchantAccount.UserID = userID
	merchantAccount.Type = model.ConnectionProviderStripeConnect
	merchantAccount.StateID.Set(model.MerchantAccountStatePending)
	merchantAccount.LiveMode = platform.liveMode
	merchantAccount.Name = "Stripe Connect"
	merchantAccount.Vault.SetString("restrictedKey", platform.restrictedKey)

	err = service.Save(session, merchantAccount, "Linked by User")

	if err == nil {
		return nil
	}

	// RULE: idx_MerchantAccount_OnePending refused this record, so another server made one first.  Use that one.
	if derp.IsConflict(err) {

		*merchantAccount = model.NewMerchantAccount()

		if err := service.Load(session, pendingStripeConnectCriteria(userID), merchantAccount); err != nil {
			return derp.Wrap(err, location, "Loading the MerchantAccount another server created", userID)
		}

		return nil
	}

	return derp.Wrap(err, location, "Creating MerchantAccount", userID)
}

// RefreshStripeConnectState asks Stripe whether a User's unfinished Stripe Connect account can take payments
// yet, and marks it READY when it can.  An account that is not pending is left alone.
func (service *MerchantAccount) RefreshStripeConnectState(session data.Session, userID primitive.ObjectID, merchantAccountID primitive.ObjectID) error {

	const location = "service.MerchantAccount.RefreshStripeConnectState"

	platform, err := service.stripeConnectPlatform(session)

	if err != nil {
		return derp.Wrap(err, location, "Loading Stripe Connect configuration")
	}

	return service.refreshStripeConnectState(session, stripeConnectRemote{}, platform, userID, merchantAccountID)
}

// refreshStripeConnectState is RefreshStripeConnectState, with the Stripe API and the domain's configuration supplied
func (service *MerchantAccount) refreshStripeConnectState(session data.Session, api stripeConnectAPI, platform stripeConnectPlatform, userID primitive.ObjectID, merchantAccountID primitive.ObjectID) error {

	const location = "service.MerchantAccount.refreshStripeConnectState"

	merchantAccount := model.NewMerchantAccount()

	if err := service.LoadByUserAndID(session, userID, merchantAccountID, &merchantAccount); err != nil {
		return derp.Wrap(err, location, "Loading MerchantAccount", merchantAccountID)
	}

	if merchantAccount.Type != model.ConnectionProviderStripeConnect {
		return derp.BadRequest(location, "MerchantAccount is not a Stripe Connect account", merchantAccountID)
	}

	if !merchantAccount.IsPending() {
		return nil
	}

	// RULE: An account that Stripe never created has nothing to ask about
	accountID := merchantAccount.Plaintext.GetString("accountId")

	if accountID == "" {
		return nil
	}

	account, err := api.Account(platform.restrictedKey, accountID)

	if err != nil {
		return derp.Wrap(err, location, "Loading Stripe account", merchantAccountID)
	}

	if !stripeapi.AccountIsReady(account) {
		return nil
	}

	merchantAccount.StateID.Set(model.MerchantAccountStateReady)

	if err := service.Save(session, &merchantAccount, "Stripe onboarding complete"); err != nil {
		return derp.Wrap(err, location, "Saving MerchantAccount", merchantAccountID)
	}

	return nil
}

// stripeConnectPlatform reads the domain's Stripe Connect key and mode from its Connection
func (service *MerchantAccount) stripeConnectPlatform(session data.Session) (stripeConnectPlatform, error) {

	const location = "service.MerchantAccount.stripeConnectPlatform"

	connection := model.NewConnection()

	if err := service.connectionService.LoadByProvider(session, model.ConnectionProviderStripeConnect, &connection); err != nil {
		return stripeConnectPlatform{}, derp.Wrap(err, location, "Loading Stripe Connect Connection")
	}

	vault, err := service.connectionService.DecryptVault(&connection, "restrictedKey")

	if err != nil {
		return stripeConnectPlatform{}, derp.Wrap(err, location, "Decrypting Vault data")
	}

	result := stripeConnectPlatform{
		restrictedKey: vault.GetString("restrictedKey"),
		liveMode:      connection.Data.GetString("liveMode") == "LIVE",
	}

	return result, nil
}

// paymentSettingsURL returns the address of the User's payment settings page
func (service *MerchantAccount) paymentSettingsURL() string {
	return service.host + "/@me/settings/payments"
}

// pendingStripeConnectCriteria finds a User's unfinished Stripe Connect account; idx_MerchantAccount_OnePending allows only one
func pendingStripeConnectCriteria(userID primitive.ObjectID) exp.Expression {
	return exp.Equal("userId", userID).
		AndEqual("type", model.ConnectionProviderStripeConnect).
		AndEqual("stateId", model.MerchantAccountStatePending)
}
