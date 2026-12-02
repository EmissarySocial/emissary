package model

import (
	"github.com/benpate/data/journal"
	"github.com/benpate/rosetta/schema"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// EncryptionKeyEncodingPlaintext marks a key whose PEM values are stored unencrypted
const EncryptionKeyEncodingPlaintext = "plaintext"

// EncryptionKey is a public/private key pair belonging to a User or a Stream
type EncryptionKey struct {
	EncryptionKeyID primitive.ObjectID `json:"encryptionKeyId" bson:"_id"`
	ParentType      string             `json:"parentType"      bson:"parentType"`
	ParentID        primitive.ObjectID `json:"parentId"        bson:"parentId"`
	Encoding        string             `json:"encoding"        bson:"encoding"`
	PublicPEM       string             `json:"publicPEM"       bson:"publicPEM"`
	PrivatePEM      string             `json:"privatePEM"      bson:"privatePEM"`

	Ed25519PublicKey string `json:"ed25519PublicKey" bson:"ed25519PublicKey"` // Public half of the key that signs integrity proofs (PKIX PEM)
	Vault            Vault  `json:"-"                bson:"vault"`            // Sealed secrets: the Ed25519 private key

	journal.Journal `json:"-" bson:",inline"`
}

// NewEncryptionKey returns a fully initialized, empty EncryptionKey
func NewEncryptionKey() EncryptionKey {
	return EncryptionKey{
		EncryptionKeyID: primitive.NewObjectID(),
		Vault:           NewVault(),
	}
}

// EncryptionKeySchema returns the rosetta schema that describes a EncryptionKey
func EncryptionKeySchema() schema.Element {
	return schema.Object{
		Properties: schema.ElementMap{
			"encryptionKeyId": schema.String{Format: "objectId", Required: true},
			"parentId":        schema.String{Format: "objectId", Required: true},
			"parentType":      schema.String{Required: true},
			"encoding":        schema.String{Required: true},
			"publicPEM":       schema.String{Required: true},
			"privatePEM":      schema.String{Required: true},
		},
	}
}

/******************************
 * data.Object Interface
 ******************************/

// ID returns the primary key of this EncryptionKey, as a string
func (encryptionKey *EncryptionKey) ID() string {
	return encryptionKey.EncryptionKeyID.Hex()
}

/******************************
 * Other Methods
 ******************************/

// HasEd25519 returns TRUE if this EncryptionKey holds an Ed25519 key, public and sealed private halves both
func (encryptionKey *EncryptionKey) HasEd25519() bool {

	if encryptionKey.Ed25519PublicKey == "" {
		return false
	}

	return encryptionKey.Vault.HasString(EncryptionKeyVaultEd25519PrivateKey)
}
