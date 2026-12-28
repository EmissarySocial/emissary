package model

import (
	"github.com/benpate/data/journal"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// JWTKey is one secret that signs and verifies a domain's JSON Web Tokens, sealed in its Vault
type JWTKey struct {
	JWTKeyID  primitive.ObjectID `json:"jwtKeyId"  bson:"_id"`                 // Unique identifier for this key (used by MongoDB)
	KeyName   string             `json:"keyName"   bson:"keyName"`             // Name of this key, written into each token's "kid" header
	Algorithm string             `json:"algorithm" bson:"algorithm"`           // Where the secret is: one of the JWTKeyAlgorithm* constants
	KeyDate   int64              `json:"keyDate"   bson:"keyDate"`             // Unix epoch (milliseconds) when the secret was made.  A copy keeps its original's date.
	Encrypted string             `json:"-"         bson:"encrypted,omitempty"` // DEPRECATED. The secret as plaintext hex, read only from a legacy key in the common database
	Vault     Vault              `json:"-"         bson:"vault"`               // Sealed secrets: the key itself

	journal.Journal `json:"-" bson:",inline"`
}

// NewJWTKey returns a fully initialized JWTKey object
func NewJWTKey() JWTKey {

	return JWTKey{
		JWTKeyID: primitive.NewObjectID(),
		Vault:    NewVault(),
	}
}

// ID implements the data.Object interface, and
//
//	returns the unique identifier for this key
func (key JWTKey) ID() string {
	return key.JWTKeyID.Hex()
}

// IsSealed returns TRUE if this key's secret is in its Vault
func (key JWTKey) IsSealed() bool {
	return key.Algorithm == JWTKeyAlgorithmVault
}

// IsPermanent returns TRUE if this key is never purged, because the tokens it signs never expire
func (key JWTKey) IsPermanent() bool {
	return key.KeyName == JWTKeyNameAPI
}
