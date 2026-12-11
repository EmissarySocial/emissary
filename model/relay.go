package model

import (
	"net/url"

	"github.com/benpate/data/journal"
	"github.com/benpate/delta"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Relay
 *
 * One Mastodon-style relay that this domain publishes its public
 * posts to. The record is the domain's subscription: switching it
 * on sends the relay a Follow of the Public collection, and the
 * relay's Accept or Reject sets the state. See RELAYS.md §1.1.
 ******************************************/

// Relay is one domain's subscription to a Mastodon-style relay
type Relay struct {
	RelayID          primitive.ObjectID `json:"relayId"          bson:"_id"`              // Unique ID for this Relay
	Label            string             `json:"label"            bson:"label"`            // Human-friendly name, which defaults to the inbox host
	InboxURL         string             `json:"inboxUrl"         bson:"inboxUrl"`         // URL of the relay's inbox, where the Follow and Undo are sent
	ActorURL         string             `json:"actorUrl"         bson:"actorUrl"`         // URL of the relay actor that accepted the Follow
	StateID          delta.String       `json:"stateId"          bson:"stateId"`          // One of the RelayState* constants
	StateDate        int64              `json:"stateDate"        bson:"stateDate"`        // Unix epoch (seconds) of the last change to StateID
	FollowActivityID string             `json:"followActivityId" bson:"followActivityId"` // ID of the Follow currently sent to the relay, if any
	IsCustom         bool               `json:"isCustom"         bson:"isCustom"`         // TRUE if an owner added this relay by hand, FALSE if it came from the relay catalog
	Software         string             `json:"software"         bson:"software"`         // Software the relay runs, copied from the relay catalog
	Sites            int                `json:"sites"            bson:"sites"`            // Number of sites the relay served when the catalog surveyed it
	Policy           string             `json:"policy"           bson:"policy"`           // Who may subscribe, one of the RelayPolicy* constants, copied from the relay catalog
	Location         string             `json:"location"         bson:"location"`         // Place the relay serves, if the catalog names one
	Focus            string             `json:"focus"            bson:"focus"`            // Audience, language, or subject the relay states, if the catalog names one

	// Embed journal to track changes
	journal.Journal `json:"-" bson:",inline"`
}

// NewRelay returns a fully initialized Relay object
func NewRelay() Relay {
	return Relay{
		RelayID: primitive.NewObjectID(),
		StateID: delta.NewString(RelayStateOff),
	}
}

// RelayFields returns the database fields that the Relays page reads
func RelayFields() []string {
	return []string{"_id", "label", "inboxUrl", "stateId", "isCustom", "software", "sites", "policy", "location", "focus"}
}

// Fields returns the database fields that the Relays page reads, and implements the FieldLister interface
func (relay Relay) Fields() []string {
	return RelayFields()
}

// HasCatalogDetails returns TRUE if this Relay carries every detail of the relay from the catalog.
// The inbox, state, label, and ID are not details, so they are not compared.
func (relay Relay) HasCatalogDetails(catalogRelay Relay) bool {
	return (relay.Software == catalogRelay.Software) &&
		(relay.Sites == catalogRelay.Sites) &&
		(relay.Policy == catalogRelay.Policy) &&
		(relay.Location == catalogRelay.Location) &&
		(relay.Focus == catalogRelay.Focus)
}

// SetCatalogDetails copies the details of the relay from the catalog onto this Relay,
// and leaves its inbox, state, label, and ID alone
func (relay *Relay) SetCatalogDetails(catalogRelay Relay) {
	relay.Software = catalogRelay.Software
	relay.Sites = catalogRelay.Sites
	relay.Policy = catalogRelay.Policy
	relay.Location = catalogRelay.Location
	relay.Focus = catalogRelay.Focus
}

// ID returns the unique ID of this Relay, and is required to implement the data.Object interface
func (relay Relay) ID() string {
	return relay.RelayID.Hex()
}

// InboxHost returns the hostname of this relay's inbox
func (relay Relay) InboxHost() string {

	if parsed, err := url.Parse(relay.InboxURL); err == nil {
		return parsed.Hostname()
	}

	return ""
}

// WebsiteURL returns the origin of the relay's inbox, such as "https://relay.example", where relay software
// serves its home page.  It returns "" when the inbox is not a web address.
func (relay Relay) WebsiteURL() string {

	parsed, err := url.Parse(relay.InboxURL)

	if err != nil {
		return ""
	}

	// RULE: Only a web address can be offered as a link
	switch parsed.Scheme {
	case "https", "http":
	default:
		return ""
	}

	if parsed.Host == "" {
		return ""
	}

	// Rebuilt from the scheme and host alone, so no user info, path, or query reaches the link
	return parsed.Scheme + "://" + parsed.Host
}

// PolicyLabel returns a human-friendly description of who may subscribe to this relay
func (relay Relay) PolicyLabel() string {

	switch relay.Policy {

	case RelayPolicyOpen:
		return "Open to all"

	case RelayPolicyApproval:
		return "Operator approves each site"

	case RelayPolicyAllowlist:
		return "Ask the operator first"
	}

	return "Policy not stated"
}

// IsActive returns TRUE if this domain wants to publish to this relay, whether or not the relay has answered yet
func (relay Relay) IsActive() bool {
	return relay.StateID.Value() != RelayStateOff
}

// IsAccepted returns TRUE if the relay accepted this domain's Follow
func (relay Relay) IsAccepted() bool {
	return relay.StateID.Value() == RelayStateAccepted
}

// StateLabel returns a human-friendly description of this Relay's state
func (relay Relay) StateLabel() string {

	switch relay.StateID.Value() {

	case RelayStatePending:
		return "Waiting for approval"

	case RelayStateAccepted:
		return "Connected"

	case RelayStateRejected:
		return "Refused"
	}

	return "Off"
}

/******************************************
 * AccessLister Interface
 ******************************************/

// State returns the current state of this Relay.
// It is part of the AccessLister interface
func (relay *Relay) State() string {
	return "default"
}

// IsAuthor returns TRUE if the provided UserID is the author of this Relay.
// It is part of the AccessLister interface
func (relay *Relay) IsAuthor(_ primitive.ObjectID) bool {
	return false
}

// IsMyself returns TRUE if this object directly represents the provided UserID.
// It is part of the AccessLister interface
func (relay *Relay) IsMyself(_ primitive.ObjectID) bool {
	return false
}

// RolesToGroupIDs returns a slice of Group IDs that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (relay *Relay) RolesToGroupIDs(roleIDs ...string) Permissions {
	return defaultRolesToGroupIDs(primitive.NilObjectID, roleIDs...)
}

// RolesToPrivilegeIDs returns a slice of Privileges that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (relay *Relay) RolesToPrivilegeIDs(_ ...string) Permissions {
	return NewPermissions()
}
