package model

import (
	"github.com/benpate/rosetta/schema"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// PrivilegeSchema returns the rosetta schema that describes a Privilege
func PrivilegeSchema() schema.Element {

	// RULE: No form may choose a Privilege's owner or Identity, so neither is declared here.
	return schema.Object{
		Properties: schema.ElementMap{
			"privilegeId":      schema.String{Format: "objectId"},
			"circleId":         schema.String{Format: "objectId", Required: false},
			"remotePersonId":   schema.String{MaxLength: 256},
			"remoteProductId":  schema.String{MaxLength: 256},
			"remotePurchaseId": schema.String{MaxLength: 256},
			"identifierType":   schema.String{Enum: []string{IdentifierTypeEmail, IdentifierTypeActivityPub}},
			"identifierValue":  schema.String{MaxLength: 256},
		},
	}
}

/*********************************
 * Getter/Setter Interfaces
 *********************************/

// GetStringOK returns the named property. Implements schema.StringGetter.
func (privilege *Privilege) GetStringOK(name string) (string, bool) {
	switch name {

	case "privilegeId":
		return privilege.PrivilegeID.Hex(), true

	case "circleId":
		return privilege.CircleID.Hex(), true
	}

	return "", false
}

// SetString writes the named property. Implements schema.StringSetter.
func (privilege *Privilege) SetString(name string, value string) bool {

	switch name {

	case "privilegeId":
		if objectID, err := primitive.ObjectIDFromHex(value); err == nil {
			privilege.PrivilegeID = objectID
			return true
		}

	case "circleId":
		if objectID, err := primitive.ObjectIDFromHex(value); err == nil {
			privilege.CircleID = objectID
			return true
		}
	}

	return false
}

// GetPointer returns a pointer to the named property. Implements schema.PointerGetter.
func (privilege *Privilege) GetPointer(name string) (any, bool) {

	switch name {

	case "remotePersonId":
		return &privilege.RemotePersonID, true

	case "remoteProductId":
		return &privilege.RemoteProductID, true

	case "remotePurchaseId":
		return &privilege.RemotePurchaseID, true

	case "identifierType":
		return &privilege.IdentifierType, true

	case "identifierValue":
		return &privilege.IdentifierValue, true
	}

	return nil, false
}
