package service

import (
	"strconv"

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
	AccountCreateV2(restrictedKey string, idempotencyKey string) (string, error)
	AccountLinkCreate(restrictedKey string, accountID string, refreshURL string, returnURL string) (stripe.AccountLink, error)
	AccountLinkCreateV2(restrictedKey string, accountID string, refreshURL string, returnURL string) (string, error)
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

// AccountCreateV2 creates a connected Account on Stripe through Accounts v2
func (stripeConnectRemote) AccountCreateV2(restrictedKey string, idempotencyKey string) (string, error) {
	return stripeapi.AccountCreateV2(restrictedKey, idempotencyKey)
}

// AccountLinkCreate creates a link to Stripe's onboarding pages
func (stripeConnectRemote) AccountLinkCreate(restrictedKey string, accountID string, refreshURL string, returnURL string) (stripe.AccountLink, error) {
	return stripeapi.AccountLinkCreate(restrictedKey, accountID, refreshURL, returnURL)
}

// AccountLinkCreateV2 creates a link to Stripe's onboarding pages for an Accounts v2 account
func (stripeConnectRemote) AccountLinkCreateV2(restrictedKey string, accountID string, refreshURL string, returnURL string) (string, error) {
	return stripeapi.AccountLinkCreateV2(restrictedKey, accountID, refreshURL, returnURL)
}

// Plaintext keys of a Stripe Connect MerchantAccount
const (
	stripeConnectAccountID    = "accountId"            // The connected account's Stripe ID
	stripeConnectAccountsAPI  = "accountsApi"          // Which Accounts API created it; empty means v1
	stripeConnectV1AttemptKey = "accountCreateAttempt" // Accounts v1 creations that Stripe refused
)

// Values of stripeConnectAccountsAPI
const (
	stripeConnectAccountsV1 = "v1"
	stripeConnectAccountsV2 = "v2"
)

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
	accountID := merchantAccount.Plaintext.GetString(stripeConnectAccountID)

	if accountID == "" {

		createdID, err := service.createStripeConnectAccount(session, api, platform, &merchantAccount)

		if err != nil {
			return "", derp.Wrap(err, location, "Creating Stripe account", merchantAccount.MerchantAccountID)
		}

		accountID = createdID
	}

	// Stripe's links are single-use, so each visit gets a new one
	onboardingURL, err := service.stripeConnectLink(api, platform, &merchantAccount, accountID)

	if err != nil {
		return "", derp.Wrap(err, location, "Creating Stripe account link", merchantAccount.MerchantAccountID)
	}

	return onboardingURL, nil
}

// createStripeConnectAccount creates the Stripe account for a pending MerchantAccount through Accounts v2,
// or through Accounts v1 on a platform that Stripe keeps off v2, and saves its ID
func (service *MerchantAccount) createStripeConnectAccount(session data.Session, api stripeConnectAPI, platform stripeConnectPlatform, merchantAccount *model.MerchantAccount) (string, error) {

	const location = "service.MerchantAccount.createStripeConnectAccount"

	// RULE: Only the platform that creates a Stripe account can use it, and an imported record has no key yet
	merchantAccount.Vault.SetString("restrictedKey", platform.restrictedKey)
	merchantAccount.LiveMode = platform.liveMode

	// RULE: The record's ID is the idempotency key, so a retry from any server reaches the same Stripe account.
	// Accounts v2 runs a refused request again, so its key never needs to change.
	accountID, err := api.AccountCreateV2(platform.restrictedKey, "merchantAccount-"+merchantAccount.MerchantAccountID.Hex()+"-v2")

	if err == nil {
		return accountID, service.saveStripeConnectAccountID(session, merchantAccount, accountID, stripeConnectAccountsV2)
	}

	if !stripeapi.IsAccountsV2Blocked(err) {
		return "", derp.Wrap(err, location, "Creating Stripe account through Accounts v2")
	}

	// Older platforms can only use Accounts v1
	account, err := api.AccountCreate(platform.restrictedKey, stripeConnectV1IdempotencyKey(merchantAccount))

	if err != nil {
		return "", service.countRefusedStripeConnectAttempt(session, merchantAccount, derp.Wrap(err, location, "Creating Stripe account through Accounts v1"))
	}

	return account.ID, service.saveStripeConnectAccountID(session, merchantAccount, account.ID, stripeConnectAccountsV1)
}

// saveStripeConnectAccountID records the Stripe account created for a MerchantAccount, and which API created it
func (service *MerchantAccount) saveStripeConnectAccountID(session data.Session, merchantAccount *model.MerchantAccount, accountID string, accountsAPI string) error {

	const location = "service.MerchantAccount.saveStripeConnectAccountID"

	merchantAccount.Plaintext.SetString(stripeConnectAccountID, accountID)
	merchantAccount.Plaintext.SetString(stripeConnectAccountsAPI, accountsAPI)

	if err := service.Save(session, merchantAccount, "Stripe account created"); err != nil {
		return derp.Wrap(err, location, "Saving Stripe account ID", merchantAccount.MerchantAccountID)
	}

	return nil
}

// countRefusedStripeConnectAttempt moves a MerchantAccount to its next Accounts v1 idempotency key after
// Stripe refused the current one, and returns the refusal
func (service *MerchantAccount) countRefusedStripeConnectAttempt(session data.Session, merchantAccount *model.MerchantAccount, refusal error) error {

	const location = "service.MerchantAccount.countRefusedStripeConnectAttempt"

	// RULE: Stripe replays a v1 refusal for a day under the same key, so the next attempt needs a new one (BUG-006259).
	// A server that saves a stale count only repeats a key, which Stripe answers as it did before.
	attempt := stripeConnectV1Attempt(merchantAccount)
	merchantAccount.Plaintext.SetString(stripeConnectV1AttemptKey, strconv.Itoa(attempt+1))

	if err := service.Save(session, merchantAccount, "Stripe refused account creation"); err != nil {
		derp.Report(derp.Wrap(err, location, "Saving the next Accounts v1 attempt", merchantAccount.MerchantAccountID))
	}

	return refusal
}

// stripeConnectLink returns a new single-use link to Stripe's onboarding for a MerchantAccount's Stripe account
func (service *MerchantAccount) stripeConnectLink(api stripeConnectAPI, platform stripeConnectPlatform, merchantAccount *model.MerchantAccount, accountID string) (string, error) {

	const location = "service.MerchantAccount.stripeConnectLink"

	refreshURL := service.host + "/.stripe-connect/connect?merchantAccountId=" + merchantAccount.MerchantAccountID.Hex()
	returnURL := service.host + "/.stripe-connect/return?merchantAccountId=" + merchantAccount.MerchantAccountID.Hex()

	// RULE: An account created through Accounts v2 is onboarded through Accounts v2
	if merchantAccount.Plaintext.GetString(stripeConnectAccountsAPI) == stripeConnectAccountsV2 {

		onboardingURL, err := api.AccountLinkCreateV2(platform.restrictedKey, accountID, refreshURL, returnURL)

		if err != nil {
			return "", derp.Wrap(err, location, "Creating Accounts v2 account link")
		}

		return onboardingURL, nil
	}

	// Otherwise, Accounts v1, which includes every record saved before Accounts v2
	accountLink, err := api.AccountLinkCreate(platform.restrictedKey, accountID, refreshURL, returnURL)

	if err != nil {
		return "", derp.Wrap(err, location, "Creating Accounts v1 account link")
	}

	return accountLink.URL, nil
}

// stripeConnectV1IdempotencyKey returns the idempotency key for a MerchantAccount's next Accounts v1 attempt
func stripeConnectV1IdempotencyKey(merchantAccount *model.MerchantAccount) string {
	return "merchantAccount-" + merchantAccount.MerchantAccountID.Hex() + "-v1-" + strconv.Itoa(stripeConnectV1Attempt(merchantAccount))
}

// stripeConnectV1Attempt returns how many Accounts v1 attempts Stripe has refused for a MerchantAccount
func stripeConnectV1Attempt(merchantAccount *model.MerchantAccount) int {

	attempt, err := strconv.Atoi(merchantAccount.Plaintext.GetString(stripeConnectV1AttemptKey))

	if (err != nil) || (attempt < 0) {
		return 0
	}

	return attempt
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
	accountID := merchantAccount.Plaintext.GetString(stripeConnectAccountID)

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
