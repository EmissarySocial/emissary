package model

import (
	"github.com/benpate/rosetta/schema"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// encryptionKeyMaxPEMLength bounds a public key in PEM, which a 2048-bit RSA key fills to about 450 bytes
const encryptionKeyMaxPEMLength = 4096

// EncryptionKeySchema returns the rosetta schema that describes an EncryptionKey
func EncryptionKeySchema() schema.Element {
	return schema.Object{
		Properties: schema.ElementMap{
			"encryptionKeyId": schema.String{Format: "objectId", Required: true},
			"parentId":        schema.String{Format: "objectId", Required: true},
			"parentType":      schema.String{Required: true, Enum: []string{EncryptionKeyTypeUser, EncryptionKeyTypeStream}},
			"algorithm":       schema.String{Required: true, Enum: []string{EncryptionKeyAlgorithmRSA, EncryptionKeyAlgorithmEd25519}},
			"encoding":        schema.String{Required: true, Enum: []string{EncryptionKeyEncodingPlaintext, EncryptionKeyEncodingVault}},
			"publicPEM":       schema.String{Format: "unsafe-any", Required: true, MaxLength: encryptionKeyMaxPEMLength}, // Verbatim, because PEM is made of line breaks
		},
	}
}

/******************************************
 * Getter Interfaces
 ******************************************/

// GetStringOK returns the string value of the named property, and TRUE if the property exists
func (encryptionKey *EncryptionKey) GetStringOK(name string) (string, bool) {

	// RULE: The private half is never read by name.  It is opened by the EncryptionKey service.
	switch name {

	case "encryptionKeyId":
		return encryptionKey.EncryptionKeyID.Hex(), true

	case "parentId":
		return encryptionKey.ParentID.Hex(), true

	case "parentType":
		return encryptionKey.ParentType, true

	case "algorithm":
		return encryptionKey.Algorithm, true

	case "encoding":
		return encryptionKey.Encoding, true

	case "publicPEM":
		return encryptionKey.PublicPEM, true
	}

	return "", false
}

/******************************************
 * Setter Interfaces
 ******************************************/

// SetString sets the named property to the provided string value, returning TRUE on success
func (encryptionKey *EncryptionKey) SetString(name string, value string) bool {

	switch name {

	case "encryptionKeyId":
		if objectID, err := primitive.ObjectIDFromHex(value); err == nil {
			encryptionKey.EncryptionKeyID = objectID
			return true
		}

	case "parentId":
		if objectID, err := primitive.ObjectIDFromHex(value); err == nil {
			encryptionKey.ParentID = objectID
			return true
		}

	case "parentType":
		encryptionKey.ParentType = value
		return true

	case "algorithm":
		encryptionKey.Algorithm = value
		return true

	case "encoding":
		encryptionKey.Encoding = value
		return true

	case "publicPEM":
		encryptionKey.PublicPEM = value
		return true
	}

	return false
}
