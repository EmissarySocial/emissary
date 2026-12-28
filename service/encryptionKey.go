package service

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"iter"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/schema"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Require 2048-bit encryption keys
const encryptionKeyBits = 2048

// EncryptionKey defines a service that tracks the (possibly external) accounts an internal User is encryptionKey.
type EncryptionKey struct {
	host      string
	masterKey string // The Domain's master key (hex), which seals every private key
}

// NewEncryptionKey returns a fully initialized EncryptionKey service
func NewEncryptionKey() EncryptionKey {
	return EncryptionKey{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *EncryptionKey) Refresh(factory *Factory) {
	service.host = factory.Host()
	service.masterKey = factory.MasterKey()
}

// Close stops any background processes controlled by this service
func (service *EncryptionKey) Close() {
	// Nothin to do here.
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the EncryptionKey collection for the provided database session
func (service *EncryptionKey) collection(session data.Session) data.Collection {
	return session.Collection("EncryptionKey")
}

// Count returns the number of records that match the provided criteria
func (service *EncryptionKey) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// List returns an iterator containing all of the EncryptionKeys who match the provided criteria
func (service *EncryptionKey) List(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {
	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// Range returns an iterator containing all of the EncryptionKeys that match the provided criteria
func (service *EncryptionKey) Range(session data.Session, criteria exp.Expression, options ...option.Option) (iter.Seq[model.EncryptionKey], error) {

	iter, err := service.List(session, criteria, options...)

	if err != nil {
		return nil, derp.Wrap(err, "service.EncryptionKey.Range", "Creating iterator", criteria)
	}

	return RangeFunc(iter, model.NewEncryptionKey), nil
}

// Load retrieves an EncryptionKey from the database
func (service *EncryptionKey) Load(session data.Session, criteria exp.Expression, encryptionKey *model.EncryptionKey) error {

	if err := service.collection(session).Load(notDeleted(criteria), encryptionKey); err != nil {
		return derp.Wrap(err, "service.EncryptionKey.Load", "Loading EncryptionKey", criteria)
	}

	return nil
}

// Save adds/updates an EncryptionKey in the database
func (service *EncryptionKey) Save(session data.Session, encryptionKey *model.EncryptionKey, note string) error {

	const location = "service.EncryptionKey.Save"

	// RULE: A key must name its owner and its algorithm, or no lookup finds it again.  The
	// validation error names the property that failed, and never the key.
	if err := schema.New(model.EncryptionKeySchema()).Validate(encryptionKey); err != nil {
		return derp.Wrap(err, location, "Validating EncryptionKey", encryptionKey.EncryptionKeyID)
	}

	// Save this EncryptionKey.  Errors name its ID, because the key carries the private key.
	if err := service.collection(session).Save(encryptionKey, note); err != nil {
		return derp.Wrap(err, location, "Saving EncryptionKey", encryptionKey.EncryptionKeyID, note)
	}

	return nil
}

// Delete removes an EncryptionKey from the database (virtual delete)
func (service *EncryptionKey) Delete(session data.Session, encryptionKey *model.EncryptionKey, note string) error {

	// Delete this EncryptionKey.  Errors name its ID, because the key carries the private key.
	if err := service.collection(session).Delete(encryptionKey, note); err != nil {
		return derp.Wrap(err, "service.EncryptionKey.Delete", "Deleting EncryptionKey", encryptionKey.EncryptionKeyID, note)
	}

	return nil
}

/******************************************
 * Custom Queries
 ******************************************/

// RangeByParentID returns an iterator over every EncryptionKey belonging to the provided parent
func (service *EncryptionKey) RangeByParentID(session data.Session, parentID primitive.ObjectID) (iter.Seq[model.EncryptionKey], error) {
	return service.Range(session, exp.Equal("parentId", parentID))
}

// LoadByParentID loads the key that an actor signs with under one algorithm, and makes that key
// if the actor has none
func (service *EncryptionKey) LoadByParentID(session data.Session, parentType string, parentID primitive.ObjectID, algorithm string, encryptionKey *model.EncryptionKey) error {

	const location = "service.EncryptionKey.LoadByParentID"

	criteria := encryptionKeyCriteria(parentType, parentID, algorithm)

	// Try to load the encryption key from the database
	if err := service.Load(session, criteria, encryptionKey); err != nil {

		// Anything other than NotFound is a real failure; a NotFound falls through to make a key
		if !derp.IsNotFound(err) {
			return derp.Wrap(err, location, "Loading EncryptionKey", parentID, algorithm)
		}
	} else {
		return nil
	}

	// Fall through means "Not Found", so create a new key
	newKey, err := service.Create(session, parentType, parentID, algorithm)

	if err == nil {
		*encryptionKey = newKey
		return nil
	}

	if !derp.IsConflict(err) {
		return derp.Wrap(err, location, "Creating new EncryptionKey", parentID, algorithm)
	}

	// RULE: When another server made this key first, the unique index refuses this one, and
	// the key that won is the one to use
	*encryptionKey = model.NewEncryptionKey()

	if err := service.Load(session, criteria, encryptionKey); err != nil {
		return derp.Wrap(err, location, "Loading the EncryptionKey another server created", parentID, algorithm)
	}

	return nil
}

/******************************************
 * Custom Actions
 ******************************************/

// Create makes a new key pair of the named algorithm for the provided parent, seals its private
// half, and saves it
func (service *EncryptionKey) Create(session data.Session, parentType string, parentID primitive.ObjectID, algorithm string) (model.EncryptionKey, error) {

	const location = "service.EncryptionKey.Create"

	// RULE: No usable master key means no key, checked before the cost of making one
	if _, err := config.DecodeMasterKey(service.masterKey); err != nil {
		return model.EncryptionKey{}, derp.Wrap(err, location, "Reading master key")
	}

	encryptionKey := model.NewEncryptionKey()
	encryptionKey.ParentType = parentType
	encryptionKey.ParentID = parentID
	encryptionKey.Algorithm = algorithm

	publicPEM, privatePEM, err := newKeyPairPEM(algorithm)

	if err != nil {
		return model.EncryptionKey{}, derp.Wrap(err, location, "Generating key pair", parentType, parentID, algorithm)
	}

	encryptionKey.PublicPEM = publicPEM

	// Seal the private half before it goes anywhere
	if err := service.seal(&encryptionKey, privatePEM); err != nil {
		return model.EncryptionKey{}, derp.Wrap(err, location, "Sealing private key", parentType, parentID, algorithm)
	}

	if err := service.Save(session, &encryptionKey, "Created"); err != nil {
		return model.EncryptionKey{}, derp.Wrap(err, location, "Saving new EncryptionKey", parentType, parentID, algorithm)
	}

	return encryptionKey, nil
}

// DeleteByParentID marks every EncryptionKey belonging to the provided parent as deleted
func (service *EncryptionKey) DeleteByParentID(session data.Session, parentID primitive.ObjectID, note string) error {

	const location = "service.EncryptionKey.DeleteByParentID"

	rangeFunc, err := service.RangeByParentID(session, parentID)

	if err != nil {
		return derp.Wrap(err, location, "Loading keys", parentID)
	}

	for encryptionKey := range rangeFunc {
		if err := service.Delete(session, &encryptionKey, note); err != nil {
			return derp.Wrap(err, location, "Deleting key", encryptionKey.EncryptionKeyID, parentID)
		}
	}

	return nil
}

/******************************************
 * Data Accessors
 ******************************************/

// GetPublicKey returns the RSA public key half of the provided EncryptionKey
func (service *EncryptionKey) GetPublicKey(encryptionKey *model.EncryptionKey) (*rsa.PublicKey, error) {

	const location = "service.EncryptionKey.GetPublicKey"

	privateKey, err := service.GetPrivateKey(encryptionKey)

	if err != nil {
		return nil, derp.Wrap(err, location, "Getting private key", encryptionKey.EncryptionKeyID)
	}

	if privateKey == nil {
		return nil, derp.Internal(location, "Private key cannot be nil")
	}

	return &privateKey.PublicKey, nil
}

// GetPrivateKey returns the RSA private key half of the provided EncryptionKey
func (service *EncryptionKey) GetPrivateKey(encryptionKey *model.EncryptionKey) (*rsa.PrivateKey, error) {

	const location = "service.EncryptionKey.GetPrivateKey"

	privatePEM, err := service.privatePEM(encryptionKey)

	if err != nil {
		return nil, derp.Wrap(err, location, "Opening private key", encryptionKey.EncryptionKeyID)
	}

	// Decode PEM block
	block, _ := pem.Decode([]byte(privatePEM))

	if block == nil {
		return nil, derp.Internal(location, "Unable to decode private key PEM", encryptionKey.EncryptionKeyID)
	}

	// The parse error is dropped, because it can quote the bytes it failed on
	privateKey, err := x509.ParsePKCS1PrivateKey(block.Bytes)

	if err != nil {
		return nil, derp.Internal(location, "Unable to parse private key", encryptionKey.EncryptionKeyID)
	}

	if privateKey == nil {
		return nil, derp.Internal(location, "Private key cannot be nil", encryptionKey.EncryptionKeyID)
	}

	return privateKey, nil
}

// Sign signs a message with the private half of the provided EncryptionKey
func (service *EncryptionKey) Sign(message []byte, encryptionKey *model.EncryptionKey) ([]byte, error) {

	privateKey, err := service.GetPrivateKey(encryptionKey)

	if err != nil {
		return nil, derp.Wrap(err, "model.EncryptionKey.Sign", "Getting private key", encryptionKey.EncryptionKeyID)
	}

	return rsa.SignPKCS1v15(rand.Reader, privateKey, 0, message)
}

// Verify confirms that a signature was made by the private half of the provided EncryptionKey
func (service *EncryptionKey) Verify(message []byte, signature []byte, encryptionKey *model.EncryptionKey) error {

	publicKey, err := service.GetPublicKey(encryptionKey)

	if err != nil {
		return derp.Wrap(err, "model.EncryptionKey.Validate", "Getting public key", encryptionKey.EncryptionKeyID)
	}

	return rsa.VerifyPKCS1v15(publicKey, 0, message, signature)
}

/******************************************
 * Other Key Metadata
 ******************************************/

// OwnerID returns the publicly accessible URL of the Actor who owns this EncryptionKey
func (service *EncryptionKey) OwnerID(encryptionKey *model.EncryptionKey) string {

	if encryptionKey.ParentType == model.EncryptionKeyTypeUser {
		return service.host + "/@" + encryptionKey.ParentID.Hex()
	}

	return service.host + "/" + encryptionKey.ParentID.Hex()
}

// KeyID returns the publicly accessible URL of this EncryptionKey
func (service *EncryptionKey) KeyID(encryptionKey *model.EncryptionKey) string {
	return service.OwnerID(encryptionKey) + "#main-key"
}

/******************************************
 * Helpers
 ******************************************/

// encryptionKeyCriteria returns the criteria that find the key an actor signs with under one algorithm
func encryptionKeyCriteria(parentType string, parentID primitive.ObjectID, algorithm string) exp.Expression {

	return exp.Equal("parentType", parentType).
		AndEqual("parentId", parentID).
		AndEqual("algorithm", algorithm)
}

// seal puts a private key into the EncryptionKey's Vault, encrypted with the Domain's master
// key, and removes any plaintext copy
func (service *EncryptionKey) seal(encryptionKey *model.EncryptionKey, privatePEM string) error {

	const location = "service.EncryptionKey.seal"

	// RULE: No usable master key means no key at all.  There is no plaintext fallback.
	masterKey, err := config.DecodeMasterKey(service.masterKey)

	if err != nil {
		return derp.Wrap(err, location, "Reading master key")
	}

	encryptionKey.Vault.SetString(model.EncryptionKeyVaultPrivateKey, privatePEM)

	if err := encryptionKey.Vault.Encrypt(masterKey); err != nil {
		return derp.Wrap(err, location, "Encrypting private key", encryptionKey.EncryptionKeyID)
	}

	encryptionKey.Encoding = model.EncryptionKeyEncodingVault
	encryptionKey.PrivatePEM = ""
	return nil
}

// privatePEM returns the private half of an EncryptionKey as PEM, opened from its Vault, or read
// from the plaintext copy of a row that has not been sealed yet
func (service *EncryptionKey) privatePEM(encryptionKey *model.EncryptionKey) (string, error) {

	const location = "service.EncryptionKey.privatePEM"

	if !encryptionKey.IsSealed() {
		return encryptionKey.PrivatePEM, nil
	}

	masterKey, err := config.DecodeMasterKey(service.masterKey)

	if err != nil {
		return "", derp.Wrap(err, location, "Reading master key")
	}

	// RULE: Read only through Decrypt.  The Vault's getters return a mask, which parses as nothing.
	values, err := encryptionKey.Vault.Decrypt(masterKey, model.EncryptionKeyVaultPrivateKey)

	if err != nil {
		return "", derp.Wrap(err, location, "Opening private key", encryptionKey.EncryptionKeyID)
	}

	return values[model.EncryptionKeyVaultPrivateKey], nil
}

// newKeyPairPEM makes a new key pair of the named algorithm, and returns its public and private halves as PEM
func newKeyPairPEM(algorithm string) (string, string, error) {

	const location = "service.newKeyPairPEM"

	switch algorithm {

	case model.EncryptionKeyAlgorithmRSA:

		privateKey, err := rsa.GenerateKey(rand.Reader, encryptionKeyBits)

		if err != nil {
			return "", "", derp.Wrap(err, location, "Generating RSA key")
		}

		return sigs.EncodePublicPEM(privateKey), sigs.EncodePrivatePEM(privateKey), nil

	case model.EncryptionKeyAlgorithmEd25519:

		publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)

		if err != nil {
			return "", "", derp.Wrap(err, location, "Generating Ed25519 key")
		}

		return encodeEd25519PEM(publicKey, privateKey)
	}

	return "", "", derp.Internal(location, "Unrecognized key algorithm", algorithm)
}
