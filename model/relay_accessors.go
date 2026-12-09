package model

import (
	"github.com/benpate/rosetta/schema"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// RelaySchema returns the rosetta schema that describes a Relay
func RelaySchema() schema.Element {
	return schema.Object{
		Properties: schema.ElementMap{
			"relayId":  schema.String{Format: "objectId"},
			"label":    schema.String{Format: "text", MaxLength: 128},
			"inboxUrl": schema.String{Format: "url", Required: true, MaxLength: 1024},
			"stateId":  schema.String{Required: true, Enum: []string{RelayStateOff, RelayStatePending, RelayStateAccepted, RelayStateRejected}}, // Required, or an empty string skips the enum and reads as no state at all
			"isActive": schema.Boolean{},
		},
	}
}

/******************************************
 * Getter Interfaces
 ******************************************/

// GetPointer returns a pointer to the named property. Implements schema.PointerGetter.
func (relay *Relay) GetPointer(name string) (any, bool) {

	if name == "label" {
		return &relay.Label, true
	}

	return nil, false
}

// GetBoolOK returns the named property. Implements schema.BoolGetter.
func (relay *Relay) GetBoolOK(name string) (bool, bool) {

	if name == "isActive" {
		return relay.IsActive(), true
	}

	return false, false
}

// GetStringOK returns the named property. Implements schema.StringGetter.
func (relay *Relay) GetStringOK(name string) (string, bool) {

	switch name {

	case "relayId":
		return relay.RelayID.Hex(), true

	case "inboxUrl":
		return relay.InboxURL, true

	// Read-only: the state changes only through "isActive", or through the relay's own answer
	case "stateId":
		return relay.StateID.Value(), true
	}

	return "", false
}

/******************************************
 * Setter Interfaces
 ******************************************/

// SetBool writes the named property. Implements schema.BoolSetter.
func (relay *Relay) SetBool(name string, value bool) bool {

	if name != "isActive" {
		return false
	}

	// RULE: switching off always means OFF, whatever the relay last said
	if !value {
		relay.StateID.Set(RelayStateOff)
		return true
	}

	// RULE: switching on sends a new Follow only from OFF. A relay that already
	// accepted, refused, or has yet to answer keeps the state it is in.
	if relay.StateID.Value() == RelayStateOff {
		relay.StateID.Set(RelayStatePending)
	}

	return true
}

// SetString writes the named property. Implements schema.StringSetter.
func (relay *Relay) SetString(name string, value string) bool {

	switch name {

	case "relayId":
		if objectID, err := primitive.ObjectIDFromHex(value); err == nil {
			relay.RelayID = objectID
			return true
		}

	case "inboxUrl":

		// RULE: A saved relay keeps its inbox, because its Follow went there.
		// A different relay is a new record (RELAYS §1.2).
		if !relay.IsNew() && (value != relay.InboxURL) {
			return false
		}

		relay.InboxURL = value
		return true
	}

	return false
}
