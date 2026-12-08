package service

import (
	"maps"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	dataslice "github.com/benpate/data-slice"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"golang.org/x/oauth2"
)

// Connection manages the third-party Connections stored on the Domain record
type Connection struct {
	domainService   *Domain
	providerService *Provider
	masterKey       string
	host            string
}

// NewConnection returns a fully populated Connection service
func NewConnection() Connection {
	return Connection{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *Connection) Refresh(factory *Factory) {
	service.domainService = factory.Domain()
	service.providerService = factory.Provider()
	service.masterKey = factory.MasterKey()
	service.host = factory.Host()
}

// Close stops any background processes controlled by this service
func (service *Connection) Close() {

}

/******************************************
 * Common Data Methods
 ******************************************/

// Count returns the number of Connections on the Domain record.  It ignores the criteria.
func (service *Connection) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return int64(len(service.connections())), nil
}

// Load copies the first Connection on the cached Domain record that matches the criteria into result
func (service *Connection) Load(session data.Session, criteria exp.Expression, result *model.Connection) error {
	const location = "service.Connection.Load"

	// Find the first Connection that matches the criteria
	connection, found := service.connections().MatchOne(criteria)

	if !found {
		return derp.NotFound(location, "No Connection found matching criteria", criteria)
	}

	// Clone the maps that callers write into, so an edit never reaches the published Domain record.
	// The vault's unexported plaintext map is still shared (see AGENTS.md).
	connection.Data = maps.Clone(connection.Data)
	connection.Vault.Encrypted = maps.Clone(connection.Vault.Encrypted)
	connection.Vault.Nonces = maps.Clone(connection.Vault.Nonces)

	*result = connection
	return nil
}

// Query returns every Connection that matches the provided criteria
func (service *Connection) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.Connection, error) {
	connections := service.connections().Match(criteria).Values()

	result := dataslice.ApplyOptions(connections, options...)
	return result, nil
}

// Save connects or disconnects a Connection through its Provider, then stores it on the Domain record
func (service *Connection) Save(session data.Session, connection *model.Connection, note string) error {

	const location = "service.Connection.Save"

	// Get the provider for this Connection
	provider, isValidProvider := service.providerService.GetProvider(connection.ProviderID)

	if !isValidProvider {
		return derp.Internal(location, "Invalid Provider", connection.ProviderID)
	}

	// Decode the EncryptionKey
	encryptionKey, err := config.DecodeMasterKey(service.masterKey)

	if err != nil {
		return derp.Wrap(err, location, "Decoding encryption key")
	}

	// Decrypt the vault data.  Values the form posted are still plaintext, and Decrypt includes them.
	vault, err := service.DecryptVault(connection)

	if err != nil {
		return derp.Wrap(err, location, "Getting vault")
	}

	// Trigger the `BeforeSave` lifecycle hook.
	if err := provider.BeforeSave(connection, vault); err != nil {
		return derp.Wrap(err, location, "Calling provider BeforeSave", connection.ProviderID)
	}

	// Validate the value before saving.  Errors name the provider, never the Connection, whose
	// token and vault are hidden from JSON but not from BSON.
	if _, err := service.Schema().Validate(connection); err != nil {
		return derp.Wrap(err, location, "Validating Connection", connection.ProviderID)
	}

	switch connection.Active {

	// Connect/Update the connection
	case true:

		if err := provider.Connect(connection, vault, service.host); err != nil {
			return derp.Wrap(err, location, "Installing connection")
		}

	// Disconnect the connection
	case false:

		if err := provider.Disconnect(connection, vault); err != nil {
			return derp.Wrap(err, location, "Installing connection")
		}
	}

	// RULE: Seal the vault only AFTER the provider runs, because Connect may add secrets of its
	// own (StripeConnect's webhook secret).  An unsealed value is never stored.
	if err := connection.Vault.Encrypt(encryptionKey); err != nil {
		return derp.Wrap(err, location, "Encrypting vault values")
	}

	// Store the Connection on the stored Domain record, never on the cached one
	writableDomain := model.NewWritableDomain()

	if err := service.domainService.Load(session, &writableDomain); err != nil {
		return derp.Wrap(err, location, "Loading Domain", connection.ProviderID)
	}

	// A record stored before Connections existed decodes with a nil map
	if writableDomain.Connections == nil {
		writableDomain.Connections = mapof.NewMatchable[model.Connection]()
	}

	writableDomain.Connections[connection.ProviderID] = *connection

	if err := service.domainService.Save(session, &writableDomain, "Updated connection: "+connection.ProviderID); err != nil {
		return derp.Wrap(err, location, "Saving Connection", connection.ProviderID, note)
	}

	return nil
}

// Delete disconnects a Connection through its Provider, then removes it from the Domain record
func (service *Connection) Delete(session data.Session, connection *model.Connection, note string) error {

	const location = "service.Connection.Delete"

	// Get the Provider for this Connection
	provider, isValidProvider := service.providerService.GetProvider(connection.ProviderID)

	if !isValidProvider {
		return derp.Internal(location, "Invalid Provider", connection.ProviderID)
	}

	// Decrypt the vault data
	vault, err := service.DecryptVault(connection)

	if err != nil {
		return derp.Wrap(err, location, "Getting vault")
	}

	// Disconnect from the Provider
	if err := provider.Disconnect(connection, vault); err != nil {
		return derp.Wrap(err, location, "Installing connection")
	}

	// Remove the Connection from the stored Domain record, never from the cached one
	writableDomain := model.NewWritableDomain()

	if err := service.domainService.Load(session, &writableDomain); err != nil {
		return derp.Wrap(err, location, "Loading Domain", connection.ProviderID)
	}

	delete(writableDomain.Connections, connection.ProviderID)

	if err := service.domainService.Save(session, &writableDomain, "Deleted connection: "+connection.ProviderID); err != nil {
		return derp.Wrap(err, location, "Deleting Connection", connection.ProviderID, note)
	}

	return nil
}

/******************************************
 * Model Service Methods
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *Connection) ObjectType() string {
	return "Connection"
}

// ObjectNew returns a fully initialized model.Connection as a data.Object.
func (service *Connection) ObjectNew() data.Object {
	result := model.NewConnection()
	return &result
}

// ObjectID returns the unique ID of the provided Connection. Implements the ModelService interface.
func (service *Connection) ObjectID(object data.Object) primitive.ObjectID {

	if group, ok := object.(*model.Connection); ok {
		return group.ConnectionID
	}

	return primitive.NilObjectID
}

// ObjectQuery returns every Connection that matches the provided criteria. Implements the ModelService interface.
func (service *Connection) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return derp.NotImplemented("service.Connection.ObjectQuery", "Querying Connections by criteria is not implemented")
}

// ObjectLoad retrieves a single Connection as a data.Object. Implements the ModelService interface.
func (service *Connection) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewConnection()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave adds or updates a Connection in the database. Implements the ModelService interface.
func (service *Connection) ObjectSave(session data.Session, object data.Object, comment string) error {
	if group, ok := object.(*model.Connection); ok {
		return service.Save(session, group, comment)
	}
	return derp.Internal("service.Connection.ObjectSave", "Invalid Object Type", object)
}

// ObjectDelete marks a Connection as deleted. Implements the ModelService interface.
func (service *Connection) ObjectDelete(session data.Session, object data.Object, comment string) error {
	if group, ok := object.(*model.Connection); ok {
		return service.Delete(session, group, comment)
	}
	return derp.Internal("service.Connection.ObjectDelete", "Invalid Object Type", object)
}

// ObjectUserCan reports whether the provided Authorization may run an action on a Connection. Implements the ModelService interface.
func (service *Connection) ObjectUserCan(object data.Object, authorization model.Authorization, action string) error {
	return derp.Unauthorized("service.Connection", "Not Authorized")
}

// Schema returns the rosetta schema that describes a Connection
func (service *Connection) Schema() schema.Schema {
	return schema.New(model.ConnectionSchema())
}

/******************************************
 * Custom Queries
 ******************************************/

// connections returns the Connections on the cached Domain record.  Callers must not modify it.
func (service *Connection) connections() mapof.Matchable[model.Connection] {
	return service.domainService.Cached().Connections
}

// QueryAll returns every Connection configured on this Domain
func (service *Connection) QueryAll(session data.Session, options ...option.Option) ([]model.Connection, error) {
	result := service.connections().Values()
	result = dataslice.ApplyOptions(result, options...)
	return result, nil
}

// ActiveByType returns the active Connections of the provided type
func (service *Connection) ActiveByType(typeID string) mapof.Matchable[model.Connection] {
	return service.connections().Match(exp.Equal("type", typeID).AndEqual("active", true))
}

// AllAsMap returns every Connection configured on this Domain, keyed by provider.  Callers must not modify it.
func (service *Connection) AllAsMap(session data.Session) mapof.Object[model.Connection] {
	return mapof.Object[model.Connection](service.connections())
}

// LoadByID retrieves a single Connection using its unique ID
func (service *Connection) LoadByID(session data.Session, connectionID primitive.ObjectID, connection *model.Connection) error {

	const location = "service.Connection.LoadByID"

	// RULE: connectionID must not be empty
	if connectionID.IsZero() {
		return derp.Internal(location, "Invalid Connection ID", connectionID)
	}

	criteria := exp.Equal("_id", connectionID)

	if err := service.Load(session, criteria, connection); err != nil {
		return derp.Wrap(err, location, "Loading Connection", connectionID)
	}

	return nil
}

// LoadByToken retrieves a single Connection using its URL token
func (service *Connection) LoadByToken(session data.Session, token string, connection *model.Connection) error {

	const location = "service.Connection.LoadByToken"

	// Convert the token to an ObjectID
	connectionID, err := primitive.ObjectIDFromHex(token)

	if err != nil {
		return derp.Wrap(err, location, "Invalid Connection ID", token)
	}

	// Load the Connection by ID
	return service.LoadByID(session, connectionID, connection)
}

// LoadActiveByType retrieves the single active Connection of the provided type
func (service *Connection) LoadActiveByType(session data.Session, typeID string, connection *model.Connection) error {

	const location = "service.Connection.LoadActiveByType"

	// RULE: typeID must not be empty
	if typeID == "" {
		return derp.Internal(location, "Invalid Type ID", typeID)
	}

	criteria := exp.Equal("type", typeID).AndEqual("active", true)

	if err := service.Load(session, criteria, connection); err != nil {
		return derp.Wrap(err, location, "Loading Connection", typeID)
	}

	return nil
}

// LoadByProvider loads a Connection that matches the given provider.
func (service *Connection) LoadByProvider(session data.Session, providerID string, connection *model.Connection) error {

	const location = "service.Connection.LoadByProvider"

	// RULE: providerID must not be empty
	if providerID == "" {
		return derp.Internal(location, "Invalid Provider ID", providerID)
	}

	criteria := exp.Equal("providerId", providerID)

	if err := service.Load(session, criteria, connection); err != nil {
		return derp.Wrap(err, location, "Loading Connection", providerID)
	}

	return nil
}

// LoadOrCreateByProvider loads a Connection that matches the given provider.  If no Connection is found, a new one is created.
func (service *Connection) LoadOrCreateByProvider(session data.Session, providerID string) (model.Connection, error) {

	const location = "service.Connection.LoadOrCreateByProvider"

	// RULE: providerID must not be empty
	if providerID == "" {
		return model.Connection{}, derp.Internal(location, "Invalid Provider ID", providerID)
	}

	result := model.NewConnection()

	criteria := exp.Equal("providerId", providerID)

	if err := service.Load(session, criteria, &result); err != nil {

		if derp.IsNotFound(err) {
			result.ProviderID = providerID
			return result, nil
		}

		return result, derp.Wrap(err, location, "Loading Connection", providerID)
	}

	return result, nil
}

// DecryptVault opens the named secrets stored in this Connection's vault
func (service *Connection) DecryptVault(connection *model.Connection, values ...string) (mapof.String, error) {
	const location = "service.Connection.DecryptVault"

	// RULE: connection must not be nil
	if connection == nil {
		return nil, derp.Internal(location, "Connection is nil")
	}

	// Decode the EncryptionKey
	encryptionKey, err := config.DecodeMasterKey(service.masterKey)

	if err != nil {
		return nil, derp.Wrap(err, location, "Decoding encryption key")
	}

	// Decrypt the vault
	result, err := connection.Vault.Decrypt(encryptionKey, values...)

	if err != nil {
		return nil, derp.Wrap(err, location, "Decrypting vault")
	}

	return result, nil
}

// GetAccessToken returns this Connection's OAuth access token, refreshing it if it has expired
func (service *Connection) GetAccessToken(connection *model.Connection) (oauth2.Token, error) {

	const location = "service.Connection.GetAccessToken"

	// NILCHECK: service cannot be nil
	if service == nil {
		return oauth2.Token{}, derp.Internal(location, "Service cannot be nil")
	}

	// NILCHECK: connection cannot be nil
	if connection == nil {
		return oauth2.Token{}, derp.Internal(location, "Connection cannot be nil")
	}

	// NILCHECK: connection.Token cannot be nil
	if connection.Token == nil {
		return oauth2.Token{}, derp.Internal(location, "Connection.Token cannot be nil", connection.ConnectionID)
	}

	// If the token is valid, then return it immediately
	if connection.Token.Valid() {
		return *connection.Token, nil
	}

	// Fall through means that we need to refresh the access token

	// Find the correct provider...
	provider, isValidProvider := service.providerService.GetProvider(connection.ProviderID)

	if !isValidProvider {
		return oauth2.Token{}, derp.Internal(location, "Invalid Provider", connection.ProviderID)
	}

	// Decrypt the vault (access keys will be in here)
	vault, err := service.DecryptVault(connection)

	if err != nil {
		return oauth2.Token{}, derp.Wrap(err, location, "Decrypting vault", connection.ProviderID)
	}

	// Refresh the Access Token according to the provider's rules
	if err := provider.Refresh(connection, vault); err != nil {
		return oauth2.Token{}, derp.Wrap(err, location, "Refreshing access token", connection.ProviderID)
	}

	// Triumphantly return the access token
	return *connection.Token, nil
}
