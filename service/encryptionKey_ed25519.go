package service

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/proof"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Ed25519 Keys
 *
 * Every User and Stream actor has an Ed25519 key beside its RSA key,
 * which signs the integrity proof on each activity it sends (FEP-8b32).
 * It is an EncryptionKey row of its own, made on first use, and its
 * private half is sealed in the row's Vault like every other key.
 ******************************************/

// ed25519KeyFragment is the fragment of the URL that an actor's Ed25519 key is published at
const ed25519KeyFragment = "#ed25519-key"

// pemTypePublicKey is the PEM block type of a PKIX public key
const pemTypePublicKey = "PUBLIC KEY"

// pemTypePrivateKey is the PEM block type of a PKCS #8 private key
const pemTypePrivateKey = "PRIVATE KEY"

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

// GetEd25519PrivateKey opens and returns the private half of an Ed25519 EncryptionKey
func (service *EncryptionKey) GetEd25519PrivateKey(encryptionKey *model.EncryptionKey) (ed25519.PrivateKey, error) {

	const location = "service.EncryptionKey.GetEd25519PrivateKey"

	privatePEM, err := service.privatePEM(encryptionKey)

	if err != nil {
		return nil, derp.Wrap(err, location, "Opening Ed25519 key", encryptionKey.EncryptionKeyID)
	}

	block, _ := pem.Decode([]byte(privatePEM))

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

// GetEd25519PublicKey returns the public half of an Ed25519 EncryptionKey
func (service *EncryptionKey) GetEd25519PublicKey(encryptionKey *model.EncryptionKey) (ed25519.PublicKey, error) {

	const location = "service.EncryptionKey.GetEd25519PublicKey"

	block, _ := pem.Decode([]byte(encryptionKey.PublicPEM))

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
func (service *EncryptionKey) PublishEd25519(session data.Session, actor mapof.Any, actorID string, parentType string, parentID primitive.ObjectID) {

	const location = "service.EncryptionKey.PublishEd25519"

	// RULE: The actor must still be served, because its RSA key signs every request it makes
	encryptionKey := model.NewEncryptionKey()

	if err := service.LoadByParentID(session, parentType, parentID, model.EncryptionKeyAlgorithmEd25519, &encryptionKey); err != nil {
		derp.Report(derp.Wrap(err, location, "Loading Ed25519 key", parentID))
		return
	}

	assertionMethod, err := service.AssertionMethod(actorID, &encryptionKey)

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
