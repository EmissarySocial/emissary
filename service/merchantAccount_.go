package service

import (
	"iter"
	"net/url"
	"slices"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/delta"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/slice"
	"github.com/benpate/rosetta/sliceof"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// MerchantAccount defines a service that manages all content merchantAccounts created and imported by Users.
type MerchantAccount struct {
	circleService     *Circle
	connectionService *Connection
	jwtService        *JWT
	identityService   *Identity
	importItemService *ImportItem
	privilegeService  *Privilege
	productService    *Product
	userService       *User
	encryptionKey     string
	host              string
}

// NewMerchantAccount returns a fully initialized MerchantAccount service
func NewMerchantAccount() MerchantAccount {
	return MerchantAccount{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *MerchantAccount) Refresh(factory *Factory) {
	service.circleService = factory.Circle()
	service.connectionService = factory.Connection()
	service.identityService = factory.Identity()
	service.importItemService = factory.ImportItem()
	service.jwtService = factory.JWT()
	service.privilegeService = factory.Privilege()
	service.productService = factory.Product()
	service.userService = factory.User()
	service.encryptionKey = factory.MasterKey()
	service.host = factory.Host()
}

// Close stops any background processes controlled by this service
func (service *MerchantAccount) Close() {
	// Nothin to do here.
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the MerchantAccount collection for the provided database session
func (service *MerchantAccount) collection(session data.Session) data.Collection {
	return session.Collection("MerchantAccount")
}

// Count returns the number of MerchantAccount records that match the provided criteria
func (service *MerchantAccount) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// Query returns an slice of allthe MerchantAccounts that match the provided criteria
func (service *MerchantAccount) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.MerchantAccount, error) {
	result := make([]model.MerchantAccount, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)

	return result, err
}

// List returns an iterator containing all of the MerchantAccounts that match the provided criteria
func (service *MerchantAccount) List(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {
	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// Range returns a Go 1.23 RangeFunc that iterates over the MerchantAccount records that match the provided criteria
func (service *MerchantAccount) Range(session data.Session, criteria exp.Expression, options ...option.Option) (iter.Seq[model.MerchantAccount], error) {

	iter, err := service.List(session, criteria, options...)

	if err != nil {
		return nil, derp.Wrap(err, "service.MerchantAccount.Range", "Creating iterator", criteria)
	}

	return RangeFunc(iter, model.NewMerchantAccount), nil
}

// Load retrieves an MerchantAccount from the database
func (service *MerchantAccount) Load(session data.Session, criteria exp.Expression, merchantAccount *model.MerchantAccount) error {

	if err := service.collection(session).Load(notDeleted(criteria), merchantAccount); err != nil {
		return derp.Wrap(err, "service.MerchantAccount.Load", "Loading MerchantAccount", criteria)
	}

	return nil
}

// Save adds/updates an MerchantAccount in the database
func (service *MerchantAccount) Save(session data.Session, merchantAccount *model.MerchantAccount, note string) error {

	const location = "service.MerchantAccount.Save"

	// Decode the EncryptionKey
	encryptionKey, err := config.DecodeMasterKey(service.encryptionKey)

	if err != nil {
		return derp.Wrap(err, location, "Decoding encryption key")
	}

	// Encrypt plaintext values in vault
	if err := merchantAccount.Vault.Encrypt(encryptionKey); err != nil {
		return derp.Wrap(err, location, "Encrypting vault values")
	}

	// RULE: A record with no state predates onboarding states, or has no onboarding, so it is finished (see model/AGENTS.md)
	if merchantAccount.StateID.Value() == "" {
		merchantAccount.StateID.Set(model.MerchantAccountStateReady)
	}

	// Validate the value before saving
	if err := service.Schema().Validate(merchantAccount); err != nil {
		return derp.Wrap(err, location, "Validating MerchantAccount")
	}

	// RULE: Only the moves of state that onboarding makes are allowed
	if err := checkMerchantAccountTransition(merchantAccount); err != nil {
		return derp.Wrap(err, location, "Checking the MerchantAccount's change of state", merchantAccount.MerchantAccountID)
	}

	// Refresh OAuth connections (if necessary)
	if err := service.Connect(merchantAccount); err != nil {
		return derp.Wrap(err, location, "Could not connect to "+merchantAccount.Type)
	}

	// Save the merchantAccount to the database
	if err := service.collection(session).Save(merchantAccount, note); err != nil {
		return derp.Wrap(err, location, "Saving MerchantAccount", merchantAccount.MerchantAccountID, note)
	}

	// The stored state is the new baseline, so a second save of this copy is not read as the same move
	merchantAccount.StateID.Reset()

	return nil
}

// checkMerchantAccountTransition refuses any change of state that onboarding does not make
func checkMerchantAccountTransition(merchantAccount *model.MerchantAccount) error {

	const location = "service.checkMerchantAccountTransition"

	if merchantAccount.StateID.NotChanged() {
		return nil
	}

	switch merchantAccount.StateID.Transition() {

	// A new account starts onboarding, an imported one arrives finished, and onboarding finishes
	case delta.NewTransition("", model.MerchantAccountStatePending),
		delta.NewTransition("", model.MerchantAccountStateReady),
		delta.NewTransition(model.MerchantAccountStatePending, model.MerchantAccountStateReady):
		return nil
	}

	return derp.BadRequest(location, "MerchantAccount cannot move between these states", merchantAccount.StateID.Original(), merchantAccount.StateID.Value())
}

// Delete removes an MerchantAccount from the database (virtual delete)
func (service *MerchantAccount) Delete(session data.Session, merchantAccount *model.MerchantAccount, note string) error {

	// Delete this MerchantAccount
	if err := service.collection(session).Delete(merchantAccount, note); err != nil {
		return derp.Wrap(err, "service.MerchantAccount.Delete", "Deleting MerchantAccount", merchantAccount.MerchantAccountID, note)
	}

	return nil
}

// HardDeleteByID removes an MerchantAccount from the database
func (service *MerchantAccount) HardDeleteByID(session data.Session, userID primitive.ObjectID, merchantAccountID primitive.ObjectID) error {

	criteria := exp.Equal("userId", userID).AndEqual("_id", merchantAccountID)
	if err := service.collection(session).HardDelete(criteria); err != nil {
		return derp.Wrap(err, "service.MerchantAccount.Delete", "Hard-deleting MerchantAccount", "userID: "+userID.Hex(), "merchantAccountID: "+merchantAccountID.Hex())
	}

	return nil
}

/******************************************
 * Model Service Methods
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *MerchantAccount) ObjectType() string {
	return "MerchantAccount"
}

// ObjectNew returns a fully initialized model.MerchantAccount as a data.Object.
func (service *MerchantAccount) ObjectNew() data.Object {
	result := model.NewMerchantAccount()
	return &result
}

// ObjectID returns the unique ID of the provided MerchantAccount. Implements the ModelService interface.
func (service *MerchantAccount) ObjectID(object data.Object) primitive.ObjectID {

	if mention, ok := object.(*model.MerchantAccount); ok {
		return mention.MerchantAccountID
	}

	return primitive.NilObjectID
}

// ObjectQuery returns every MerchantAccount that matches the provided criteria. Implements the ModelService interface.
func (service *MerchantAccount) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return service.collection(session).Query(result, notDeleted(criteria), options...)
}

// ObjectLoad retrieves a single MerchantAccount as a data.Object. Implements the ModelService interface.
func (service *MerchantAccount) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewMerchantAccount()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave adds or updates a MerchantAccount in the database. Implements the ModelService interface.
func (service *MerchantAccount) ObjectSave(session data.Session, object data.Object, comment string) error {
	if merchantAccount, ok := object.(*model.MerchantAccount); ok {
		return service.Save(session, merchantAccount, comment)
	}
	return derp.Internal("service.MerchantAccount.ObjectSave", "Invalid Object Type", object)
}

// ObjectDelete marks a MerchantAccount as deleted. Implements the ModelService interface.
func (service *MerchantAccount) ObjectDelete(session data.Session, object data.Object, comment string) error {
	if merchantAccount, ok := object.(*model.MerchantAccount); ok {
		return service.Delete(session, merchantAccount, comment)
	}
	return derp.Internal("service.MerchantAccount.ObjectDelete", "Invalid Object Type", object)
}

// ObjectUserCan reports whether the provided Authorization may run an action on a MerchantAccount. Implements the ModelService interface.
func (service *MerchantAccount) ObjectUserCan(object data.Object, authorization model.Authorization, action string) error {
	return derp.Unauthorized("service.MerchantAccount.ObjectUserCan", "Not Authorized")
}

// Schema returns the rosetta schema that describes a MerchantAccount
func (service *MerchantAccount) Schema() schema.Schema {
	return schema.New(model.MerchantAccountSchema())
}

/******************************************
 * Custom Queries
 ******************************************/

// AvailableMerchantAccounts returns the payment providers this Domain has connected, as LookupCodes
func (service *MerchantAccount) AvailableMerchantAccounts(session data.Session) (sliceof.Object[form.LookupCode], error) {

	// Query configured Connections
	connections := service.connectionService.ActiveByType(model.ConnectionTypeUserPayment).Values()

	// Map the connections to LookupCodes
	result := slice.Map(connections, model.ConnectionAsLookupCode)

	// Done.
	return result, nil
}

// QueryIDOnly returns just the IDs of the MerchantAccount records that match the provided criteria
func (service *MerchantAccount) QueryIDOnly(session data.Session, criteria exp.Expression, options ...option.Option) (sliceof.Object[model.IDOnly], error) {
	result := make([]model.IDOnly, 0)
	options = append(options, option.Fields("_id"))
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// QueryByUser returns every MerchantAccount that belongs to the provided User
func (service *MerchantAccount) QueryByUser(session data.Session, userID primitive.ObjectID, options ...option.Option) (sliceof.Object[model.MerchantAccount], error) {

	const location = "service.MerchantAccount.QueryByUser"

	// RULE: Require a valid UserID
	if userID.IsZero() {
		return nil, derp.Validation("UserID cannot be zero")
	}

	criteria := exp.Equal("userId", userID)

	// Load the Merchant Accounts for this User
	result, err := service.Query(session, criteria, options...)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading merchant accounts")
	}

	return result, nil
}

// QueryConnectedByUser returns every MerchantAccount that belongs to the provided User and is not still
// in onboarding.  A record saved before states existed has no state, and counts as connected.
func (service *MerchantAccount) QueryConnectedByUser(session data.Session, userID primitive.ObjectID, options ...option.Option) (sliceof.Object[model.MerchantAccount], error) {

	const location = "service.MerchantAccount.QueryConnectedByUser"

	// RULE: Require a valid UserID
	if userID.IsZero() {
		return nil, derp.Validation("UserID cannot be zero")
	}

	criteria := exp.Equal("userId", userID).AndNotEqual("stateId", model.MerchantAccountStatePending)

	result, err := service.Query(session, criteria, options...)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading merchant accounts")
	}

	return result, nil
}

// LoadByID retrieves a single MerchantAccount using its unique ID
func (service *MerchantAccount) LoadByID(session data.Session, merchantAccountID primitive.ObjectID, merchantAccount *model.MerchantAccount) error {

	// RULE: Require a valid MerchantAccountID
	if merchantAccountID.IsZero() {
		return derp.Validation("MerchantAccountID cannot be zero")
	}

	criteria := exp.Equal("_id", merchantAccountID)
	return service.Load(session, criteria, merchantAccount)
}

// LoadByUserAndID retrieves a MerchantAccount that belongs to the provided User, using its unique ID
func (service *MerchantAccount) LoadByUserAndID(session data.Session, userID primitive.ObjectID, merchantAccountID primitive.ObjectID, merchantAccount *model.MerchantAccount) error {

	// RULE: Require a valid UserID
	if userID.IsZero() {
		return derp.Validation("UserID cannot be zero")
	}

	// RULE: Require a valid MerchantAccountID
	if merchantAccountID.IsZero() {
		return derp.Validation("MerchantAccountID cannot be zero")
	}

	criteria := exp.Equal("_id", merchantAccountID).AndEqual("userId", userID)
	return service.Load(session, criteria, merchantAccount)
}

// LoadByToken retrieves a single MerchantAccount using its URL token
func (service *MerchantAccount) LoadByToken(session data.Session, token string, merchantAccount *model.MerchantAccount) error {

	const location = "service.MerchantAccount.LoadByToken"

	// RULE: Require a valid Token
	if token == "" {
		return derp.Validation("Token cannot be empty")
	}

	merchantAccountID, err := primitive.ObjectIDFromHex(token)

	if err != nil {
		return derp.Wrap(err, location, "Invalid Token", token)
	}

	return service.LoadByID(session, merchantAccountID, merchantAccount)
}

// LoadByUserAndToken retrieves a MerchantAccount that belongs to the provided User, using its URL token
func (service *MerchantAccount) LoadByUserAndToken(session data.Session, userID primitive.ObjectID, token string, merchantAccount *model.MerchantAccount) error {

	const location = "service.MerchantAccount.LoadByUserAndToken"

	// RULE: Require a valid UserID
	if userID.IsZero() {
		return derp.Validation("UserID cannot be zero")
	}

	// RULE: Require a valid Token
	if token == "" {
		return derp.Validation("Token cannot be empty")
	}

	merchantAccountID, err := primitive.ObjectIDFromHex(token)

	if err != nil {
		return derp.Wrap(err, location, "Invalid Token", token)
	}

	return service.LoadByUserAndID(session, userID, merchantAccountID, merchantAccount)
}

// RangeByUserID returns a RangeFunc that yields all MerchantAccounts owned by the provided UserID
func (service *MerchantAccount) RangeByUserID(session data.Session, userID primitive.ObjectID) (iter.Seq[model.MerchantAccount], error) {
	criteria := exp.Equal("userId", userID)
	return service.Range(session, criteria)
}

// DeleteByUserID deletes all MerchantAccounts owned by the provided UserID
func (service *MerchantAccount) DeleteByUserID(session data.Session, userID primitive.ObjectID, note string) error {

	const location = "service.MerchantAccount.DeleteByUserID"

	// Retrieve all MerchantAccounts
	merchantAccounts, err := service.RangeByUserID(session, userID)

	if err != nil {
		return derp.Wrap(err, location, "Querying merchantAccounts by UserID", userID)
	}

	// Delete each merchantAccount
	for merchantAccount := range merchantAccounts {
		if err := service.Delete(session, &merchantAccount, note); err != nil {
			return derp.Wrap(err, location, "Deleting MerchantAccount", merchantAccount.MerchantAccountID)
		}
	}

	// Success
	return nil
}

/******************************************
 * Custom Actions
 ******************************************/

// DecryptVault opens the named API credentials stored in this MerchantAccount's vault
func (service *MerchantAccount) DecryptVault(merchantAccount *model.MerchantAccount, values ...string) (mapof.String, error) {

	const location = "service.MerchantAccount.DecryptVault"

	/*
		REMOVEING THIS UNTIL WE HAVE AN INTEGRATION THAT DOESN'T USE PERMANENT API KEYS.
		FOR NOW, STRIPE DOESN'T REQUIRE US TO RENEW API KEYS, SO LET'S JUST NOT.
		// Before retrieving the API keys, make sure they are up to date
		if err := service.RefreshAPIKeys(merchantAccount); err != nil {
			return nil, derp.Wrap(err, location, "Refreshing API keys")
		}
	*/

	// Decode the encryption key
	encryptionKey, err := config.DecodeMasterKey(service.encryptionKey)
	if err != nil {
		return nil, derp.Wrap(err, location, "Decoding encryption key")
	}

	// Open the Vault to get the clientID and secret key
	vault, err := merchantAccount.Vault.Decrypt(encryptionKey, values...)
	if err != nil {
		return nil, derp.Wrap(err, location, "Decrypting vault data")
	}

	// Return vault data to the caller
	return vault, nil
}

/******************************************
 * Provider-Specific Methods
 ******************************************/

// GetCheckoutURL returns the payment provider's hosted checkout URL for the provided Product
func (service *MerchantAccount) GetCheckoutURL(merchantAccount *model.MerchantAccount, product *model.Product, returnURL string, customerEmail string) (string, error) {

	switch merchantAccount.Type {

	// case model.ConnectionProviderStripe:
	//	return service.stripe_getCheckoutURL(merchantAccount, product, returnURL, customerEmail)

	case model.ConnectionProviderStripeConnect:
		return service.stripe_getCheckoutURL(merchantAccount, product, returnURL, customerEmail)
	}

	return "", derp.BadRequest("service.MerchantAccount.GetCheckoutURL", "Invalid MerchantAccount Type", merchantAccount.Type)
}

// ParseCheckoutResponse converts a payment provider's checkout callback into the Privilege it granted
func (service *MerchantAccount) ParseCheckoutResponse(session data.Session, merchantAccount *model.MerchantAccount, product *model.Product, transactionID string, queryParams url.Values) (model.Privilege, error) {

	const location = "service.MerchantAccount.ParseCheckoutResponse"

	var getter func(data.Session, *model.MerchantAccount, *model.Product, string, url.Values) (model.Privilege, error)

	// Find the appropriate getter function for this MerchantAccount type
	switch merchantAccount.Type {

	// case model.ConnectionProviderStripe:
	//	getter = service.stripe_getPrivilegeFromCheckoutResponse

	case model.ConnectionProviderStripeConnect:
		getter = service.stripe_getPrivilegeFromCheckoutResponse

	default:
		return model.Privilege{}, derp.BadRequest(location, "Invalid MerchantAccount Type", merchantAccount.Type)
	}

	// Retrieve the Privilege record from the checkout response
	privilege, err := getter(session, merchantAccount, product, transactionID, queryParams)

	if err != nil {
		return model.Privilege{}, derp.Wrap(err, location, "Processing checkout response")
	}

	// Save the (new?) Privilege record to the database
	if err := service.privilegeService.Save(session, &privilege, "Created from Checkout"); err != nil {
		return model.Privilege{}, derp.Wrap(err, location, "Syncing privilege records")
	}

	// Success!
	return privilege, nil
}

// Connect refreshes this MerchantAccount's API credentials, if they are close to expiring
func (service *MerchantAccount) Connect(merchantAccount *model.MerchantAccount) error {

	// RULE: Do not refresh API keys if they will not expire within the next hour
	if merchantAccount.APIKeyExpirationDate > time.Now().Add(-1*time.Hour).Unix() {
		return nil
	}

	switch merchantAccount.Type {

	//case model.ConnectionProviderStripe:
	//	return service.stripe_Connect(merchantAccount)

	case model.ConnectionProviderStripeConnect:
		return service.stripeConnect_Connect(merchantAccount)
	}

	return derp.Internal("service.MerchantAccount.RefreshMerchantAccount", "Invalid MerchantAccount Type", merchantAccount.Type)

}

// RemoteProductsByUser retrieves all available products configured in the remote MerchantAccount(s) of a specific User
func (service *MerchantAccount) RemoteProductsByUser(session data.Session, userID primitive.ObjectID) (sliceof.Object[model.MerchantAccount], sliceof.Object[model.Product], error) {

	const location = "service.MerchantAccount.RemoteProductsByUser"

	// RULE: Require a valid UserID
	if userID.IsZero() {
		return nil, nil, derp.Validation("UserID cannot be zero")
	}

	// Get every MerchantAccount for this User that has finished onboarding
	merchantAccounts, err := service.QueryConnectedByUser(session, userID)

	if err != nil {
		return nil, nil, derp.Wrap(err, location, "Loading merchant accounts")
	}

	result := sliceof.NewObject[model.Product]()

	for _, merchantAccount := range merchantAccounts {

		remoteProducts, err := service.getRemoteProducts(&merchantAccount)

		if err != nil {
			return nil, nil, derp.Wrap(err, location, "Loading products for merchant account", merchantAccount.MerchantAccountID)
		}

		result = append(result, remoteProducts...)
	}

	// Sort the final result
	slices.SortFunc(result, model.SortProducts)

	return merchantAccounts, result, nil
}

// getRemoteProducts lists all of the products configured by a remote service
func (service *MerchantAccount) getRemoteProducts(merchantAccount *model.MerchantAccount, productIDs ...string) (sliceof.Object[model.Product], error) {

	const location = "service.MerchantAccount.getRemoteProducts"

	switch merchantAccount.Type {

	// case model.ConnectionProviderStripe:
	//	return service.stripe_getPrices(merchantAccount, productIDs...)

	case model.ConnectionProviderStripeConnect:
		return service.stripe_getPrices(merchantAccount, productIDs...)
	}

	// If we get here, the merchant account type is not supported
	return nil, derp.Internal(location, "Invalid MerchantAccount Type", merchantAccount.Type)
}

// CancelPrivilege cancels a purchased Privilege with the payment provider that issued it
func (service *MerchantAccount) CancelPrivilege(session data.Session, privilege *model.Privilege) error {

	const location = "service.MerchantAccount.CancelPrivilege"

	merchantAccount := model.NewMerchantAccount()

	if err := service.LoadByID(session, privilege.MerchantAccountID, &merchantAccount); err != nil {
		return derp.Wrap(err, "service.MerchantAccount.CancelPrivilege", "Loading MerchantAccount for Privilege", privilege.PrivilegeID)
	}

	switch merchantAccount.Type {

	// case model.ConnectionProviderStripe:
	//	return service.stripe_CancelPrivilege(&merchantAccount, privilege)

	case model.ConnectionProviderStripeConnect:
		return service.stripe_CancelPrivilege(&merchantAccount, privilege)
	}

	return derp.Internal(location, "Invalid MerchantAccount Type", merchantAccount.Type)
}
