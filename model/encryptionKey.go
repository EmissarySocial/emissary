package model

import (
	"github.com/benpate/data/journal"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// EncryptionKey is one public/private key pair belonging to a User or a Stream.  An actor has
// one EncryptionKey for each algorithm it signs with.
type EncryptionKey struct {
	EncryptionKeyID primitive.ObjectID `json:"encryptionKeyId" bson:"_id"`
	ParentType      string             `json:"parentType"      bson:"parentType"`
	ParentID        primitive.ObjectID `json:"parentId"        bson:"parentId"`
	Algorithm       string             `json:"algorithm"       bson:"algorithm"`            // One of the EncryptionKeyAlgorithm* constants
	Encoding        string             `json:"encoding"        bson:"encoding"`             // Where the private half is: one of the EncryptionKeyEncoding* constants
	PublicPEM       string             `json:"publicPEM"       bson:"publicPEM"`            // Public half, as PEM
	PrivatePEM      string             `json:"-"               bson:"privatePEM,omitempty"` // DEPRECATED. Private half in plaintext, read only until the row is sealed
	Vault           Vault              `json:"-"               bson:"vault"`                // Sealed secrets: the private half

	journal.Journal `json:"-" bson:",inline"`
}

// NewEncryptionKey returns a fully initialized, empty EncryptionKey
func NewEncryptionKey() EncryptionKey {
	return EncryptionKey{
		EncryptionKeyID: primitive.NewObjectID(),
		Vault:           NewVault(),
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

// IsSealed returns TRUE if this EncryptionKey's private half is in its Vault
func (encryptionKey *EncryptionKey) IsSealed() bool {
	return encryptionKey.Encoding == EncryptionKeyEncodingVault
}
