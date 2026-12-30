package model

import (
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/schema"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// KeyPackageSchema returns the validation schema for KeyPackage records
func KeyPackageSchema() schema.Element {
	return schema.Object{
		Properties: schema.ElementMap{
			"keyPackageId":  schema.String{Format: "objectId", Required: true},
			"userId":        schema.String{Format: "objectId", Required: true},
			"mediaType":     schema.String{Enum: []string{vocab.MediaTypeMLS}, Required: true},
			"encoding":      schema.String{Enum: []string{vocab.EncodingTypeBase64}, Required: true},
			"content":       schema.String{Required: true},
			"summary":       schema.String{MaxLength: 256},
			"generatorId":   schema.String{Required: true},
			"generatorName": schema.String{Required: true},
			"ciphersuite":   schema.String{Required: true},
		},
	}
}

/******************************************
 * Getter Interfaces
 ******************************************/

// GetStringOK returns the string value of the named property, and TRUE if the property exists
func (keyPackage *KeyPackage) GetStringOK(name string) (string, bool) {
	switch name {

	case "keyPackageId":
		return keyPackage.KeyPackageID.Hex(), true

	case "userId":
		return keyPackage.UserID.Hex(), true

	case "mediaType":
		return keyPackage.MediaType, true

	case "encoding":
		return keyPackage.Encoding, true

	case "content":
		return keyPackage.Content, true

	case "summary":
		return keyPackage.Summary, true

	case "generatorId":
		return keyPackage.GeneratorID, true

	case "generatorName":
		return keyPackage.GeneratorName, true

	case "ciphersuite":
		return keyPackage.Ciphersuite, true
	}

	return "", false
}

/******************************************
 * Setter Interfaces
 ******************************************/

// SetString sets the named property to the provided string value, returning TRUE on success
func (keyPackage *KeyPackage) SetString(name string, value string) bool {
	switch name {

	case "keyPackageId":
		if objectID, err := primitive.ObjectIDFromHex(value); err == nil {
			keyPackage.KeyPackageID = objectID
			return true
		}

	case "userId":
		if objectID, err := primitive.ObjectIDFromHex(value); err == nil {
			keyPackage.UserID = objectID
			return true
		}

	case "mediaType":
		keyPackage.MediaType = value
		return true

	case "encoding":
		keyPackage.Encoding = value
		return true

	case "content":
		keyPackage.Content = value
		return true

	case "summary":
		keyPackage.Summary = value
		return true

	case "generatorId":
		keyPackage.GeneratorID = value
		return true

	case "generatorName":
		keyPackage.GeneratorName = value
		return true

	case "ciphersuite":
		keyPackage.Ciphersuite = value
		return true
	}

	return false
}
