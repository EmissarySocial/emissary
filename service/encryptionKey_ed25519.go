package service

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/hannibal/proof"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Ed25519 Keys
 *
 * Every User and Stream actor has an Ed25519 key beside its RSA key,
 * which signs the integrity proof on each activity it sends (FEP-8b32).
 * The private half is sealed with the Domain's master key from the
 * moment it is made, and is never stored in plaintext.
 ******************************************/

// ed25519KeyFragment is the fragment of the URL that an actor's Ed25519 key is published at
const ed25519KeyFragment = "#ed25519-key"

// pemTypePublicKey is the PEM block type of a PKIX public key
const pemTypePublicKey = "PUBLIC KEY"

// pemTypePrivateKey is the PEM block type of a PKCS #8 private key
const pemTypePrivateKey = "PRIVATE KEY"

// LoadEd25519 loads the EncryptionKey of a User or Stream, and makes its Ed25519 key on first use
func (service *EncryptionKey) LoadEd25519(session data.Session, parentType string, parentID primitive.ObjectID, encryptionKey *model.EncryptionKey) error {

	const location = "service.EncryptionKey.LoadEd25519"

	// Load the row, which this creates with an RSA key if the actor has none
	if err := service.LoadByParentID(session, parentType, parentID, encryptionKey); err != nil {
		return derp.Wrap(err, location, "Loading EncryptionKey", parentID)
	}

	if err := service.EnsureEd25519(session, encryptionKey); err != nil {
		return derp.Wrap(err, location, "Making Ed25519 key", parentID)
	}

	return nil
}

// EnsureEd25519 gives a loaded EncryptionKey its Ed25519 key, if it has none.  Servers that
// make one at the same moment all end up holding the key that was stored first.
func (service *EncryptionKey) EnsureEd25519(session data.Session, encryptionKey *model.EncryptionKey) error {

	const location = "service.EncryptionKey.EnsureEd25519"

	if encryptionKey.HasEd25519() {
		return nil
	}

	// Make a key, and store it only if the row still has none
	if err := service.createEd25519(session, encryptionKey.EncryptionKeyID); err != nil {
		return derp.Wrap(err, location, "Creating Ed25519 key", encryptionKey.EncryptionKeyID)
	}

	// RULE: Read back what is stored, never what was just made, because another server's key may have won
	stored := model.NewEncryptionKey()

	if err := service.Load(session, exp.Equal("_id", encryptionKey.EncryptionKeyID), &stored); err != nil {
		return derp.Wrap(err, location, "Reloading EncryptionKey", encryptionKey.EncryptionKeyID)
	}

	if !stored.HasEd25519() {
		return derp.Internal(location, "Ed25519 key was not stored", encryptionKey.EncryptionKeyID)
	}

	*encryptionKey = stored
	return nil
}

// createEd25519 makes a new Ed25519 key, seals it, and writes it to a row that has none
func (service *EncryptionKey) createEd25519(session data.Session, encryptionKeyID primitive.ObjectID) error {

	const location = "service.EncryptionKey.createEd25519"

	// RULE: No usable master key means no key at all.  There is no plaintext fallback.
	masterKey, err := config.DecodeMasterKey(service.masterKey)

	if err != nil {
		return derp.Wrap(err, location, "Reading master key")
	}

	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)

	if err != nil {
		return derp.Wrap(err, location, "Generating Ed25519 key")
	}

	publicPEM, privatePEM, err := encodeEd25519PEM(publicKey, privateKey)

	if err != nil {
		return derp.Wrap(err, location, "Encoding Ed25519 key")
	}

	// Seal the private half before it goes anywhere
	vault := model.NewVault()
	vault.SetString(model.EncryptionKeyVaultEd25519PrivateKey, privatePEM)

	if err := vault.Encrypt(masterKey); err != nil {
		return derp.Wrap(err, location, "Sealing Ed25519 key")
	}

	// RULE: One $set that matches only while the sealed key is absent, so a key is never replaced.
	// A second key would break every proof the first one already signed.
	sealedPath := "vault.encrypted." + model.EncryptionKeyVaultEd25519PrivateKey
	noncePath := "vault.nonces." + model.EncryptionKeyVaultEd25519PrivateKey

	criteria := exp.Equal("_id", encryptionKeyID).
		AndEqual(sealedPath, nil).
		AndEqual("deleteDate", 0)

	update := bson.M{
		"$set": bson.M{
			"ed25519PublicKey": publicPEM,
			sealedPath:         vault.Encrypted[model.EncryptionKeyVaultEd25519PrivateKey],
			noncePath:          vault.Nonces[model.EncryptionKeyVaultEd25519PrivateKey],
		},
	}

	// The error names the row only, because the update carries the key
	if err := queries.RawUpdate(session.Context(), service.collection(session), criteria, update); err != nil {
		return derp.Internal(location, "Storing Ed25519 key", encryptionKeyID, derp.ErrorCode(err))
	}

	return nil
}

// encodeEd25519PEM returns an Ed25519 key pair as PEM: the public half as PKIX, the private as PKCS #8
func encodeEd25519PEM(publicKey ed25519.PublicKey, privateKey ed25519.PrivateKey) (string, string, error) {

	const location = "service.encodeEd25519PEM"

	publicBytes, err := x509.MarshalPKIXPublicKey(publicKey)

	if err != nil {
		return "", "", derp.Wrap(err, location, "Encoding public key")
	}

	privateBytes, err := x509.MarshalPKCS8PrivateKey(privateKey)

	if err != nil {
		return "", "", derp.Wrap(err, location, "Encoding private key")
	}

	publicPEM := pem.EncodeToMemory(&pem.Block{Type: pemTypePublicKey, Bytes: publicBytes})
	privatePEM := pem.EncodeToMemory(&pem.Block{Type: pemTypePrivateKey, Bytes: privateBytes})

	return string(publicPEM), string(privatePEM), nil
}

// GetEd25519PrivateKey opens and returns the Ed25519 private key of the provided EncryptionKey
func (service *EncryptionKey) GetEd25519PrivateKey(encryptionKey *model.EncryptionKey) (ed25519.PrivateKey, error) {

	const location = "service.EncryptionKey.GetEd25519PrivateKey"

	masterKey, err := config.DecodeMasterKey(service.masterKey)

	if err != nil {
		return nil, derp.Wrap(err, location, "Reading master key")
	}

	// RULE: Read only through Decrypt.  The Vault's getters return a mask, which parses as nothing.
	values, err := encryptionKey.Vault.Decrypt(masterKey, model.EncryptionKeyVaultEd25519PrivateKey)

	if err != nil {
		return nil, derp.Wrap(err, location, "Opening Ed25519 key", encryptionKey.EncryptionKeyID)
	}

	block, _ := pem.Decode([]byte(values[model.EncryptionKeyVaultEd25519PrivateKey]))

	if block == nil {
		return nil, derp.Internal(location, "EncryptionKey has no Ed25519 private key", encryptionKey.EncryptionKeyID)
	}

	// The parse error is dropped, because it can quote the bytes it failed on
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)

	if err != nil {
		return nil, derp.Internal(location, "Unable to parse Ed25519 private key", encryptionKey.EncryptionKeyID)
	}

	privateKey, isEd25519 := parsed.(ed25519.PrivateKey)

	if !isEd25519 {
		return nil, derp.Internal(location, "Stored key is not an Ed25519 key", encryptionKey.EncryptionKeyID)
	}

	return privateKey, nil
}

// GetEd25519PublicKey returns the Ed25519 public key of the provided EncryptionKey
func (service *EncryptionKey) GetEd25519PublicKey(encryptionKey *model.EncryptionKey) (ed25519.PublicKey, error) {

	const location = "service.EncryptionKey.GetEd25519PublicKey"

	block, _ := pem.Decode([]byte(encryptionKey.Ed25519PublicKey))

	if block == nil {
		return nil, derp.Internal(location, "EncryptionKey has no Ed25519 public key", encryptionKey.EncryptionKeyID)
	}

	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)

	if err != nil {
		return nil, derp.Wrap(err, location, "Parsing Ed25519 public key", encryptionKey.EncryptionKeyID)
	}

	publicKey, isEd25519 := parsed.(ed25519.PublicKey)

	if !isEd25519 {
		return nil, derp.Internal(location, "Stored key is not an Ed25519 key", encryptionKey.EncryptionKeyID)
	}

	return publicKey, nil
}

// PublishEd25519 adds an actor's Ed25519 key to its actor document, making the key on first use.
// A key that cannot be made or read is reported, and the document is served without one.
func (service *EncryptionKey) PublishEd25519(session data.Session, actor mapof.Any, actorID string, encryptionKey *model.EncryptionKey) {

	const location = "service.EncryptionKey.PublishEd25519"

	// RULE: The actor must still be served, because its RSA key signs every request it makes
	if err := service.EnsureEd25519(session, encryptionKey); err != nil {
		derp.Report(derp.Wrap(err, location, "Making Ed25519 key", encryptionKey.EncryptionKeyID))
		return
	}

	assertionMethod, err := service.AssertionMethod(actorID, encryptionKey)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Publishing Ed25519 key", encryptionKey.EncryptionKeyID))
		return
	}

	actor[vocab.PropertyAssertionMethod] = assertionMethod
}

// Ed25519KeyID returns the URL that an actor's Ed25519 key is published at
func Ed25519KeyID(actorID string) string {
	return actorID + ed25519KeyFragment
}

// AssertionMethod returns the `assertionMethod` value of an actor document: the actor's Ed25519
// key as a Multikey (FEP-521a), in the one inline shape that Mastodon reads
func (service *EncryptionKey) AssertionMethod(actorID string, encryptionKey *model.EncryptionKey) ([]any, error) {

	const location = "service.EncryptionKey.AssertionMethod"

	publicKey, err := service.GetEd25519PublicKey(encryptionKey)

	if err != nil {
		return nil, derp.Wrap(err, location, "Reading Ed25519 public key", encryptionKey.EncryptionKeyID)
	}

	// RULE: The key's id is the actor's id plus a fragment, and its controller is the actor's id
	result := []any{
		mapof.Any{
			vocab.PropertyID:                 Ed25519KeyID(actorID),
			vocab.PropertyType:               vocab.SecurityTypeMultikey,
			vocab.PropertyController:         actorID,
			vocab.PropertyPublicKeyMultibase: proof.EncodeEd25519PublicKey(publicKey),
		},
	}

	return result, nil
}
