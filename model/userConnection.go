package model

import (
	"github.com/benpate/data/journal"
	"github.com/benpate/delta"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * User Connection
 *
 * One User's connection to an external service that acts on their behalf.
 * Secrets live in the Vault, which never exports; everything else -- remote
 * IDs, routing, provider settings -- lives in Data. `IsActive` is the User's
 * own switch. A save queues the task that installs or removes the connection at
 * the remote service, and that task records the outcome in StateID. See MAILING-LISTS.md.
 ******************************************/

// UserConnection represents one User's connection to a single external service
type UserConnection struct {
	UserConnectionID primitive.ObjectID `json:"userConnectionId" bson:"_id"`          // Unique ID for this connection
	UserID           primitive.ObjectID `json:"userId"           bson:"userId"`       // Unique ID of the User who owns this connection
	Type             string             `json:"type"             bson:"type"`         // Internal identifier of the remote service (MAILCHIMP, etc.)
	IsActive         delta.Bool         `json:"isActive"         bson:"isActive"`     // TRUE if this connection should be installed at the remote service
	StateID          delta.String       `json:"stateId"          bson:"stateId"`      // Health of the connection, one of the UserConnectionState* constants
	StateMessage     string             `json:"stateMessage"     bson:"stateMessage"` // Why the connection is not READY, written for the User
	Data             mapof.String       `json:"data"             bson:"data"`         // Non-secret settings and remote IDs
	Vault            Vault              `json:"-"                bson:"vault"`        // Secrets for this connection (encrypted at rest)

	// Embed journal to track changes
	journal.Journal `json:"-" bson:",inline"`
}

// NewUserConnection returns a fully initialized UserConnection object
func NewUserConnection() UserConnection {
	return UserConnection{
		UserConnectionID: primitive.NewObjectID(),
		IsActive:         delta.NewBool(false),
		StateID:          delta.NewString(UserConnectionStatePending),
		Data:             mapof.NewString(),
		Vault:            NewVault(),
	}
}

// RULE: this type deliberately has NO Fields() projection. A projection that omitted
// `vault` or `data` would make a configured connection read as unconfigured -- silently
// stopping a sync, or comparing a presented secret against an empty stored one.

// ID returns the unique ID of this UserConnection
func (userConnection UserConnection) ID() string {
	return userConnection.UserConnectionID.Hex()
}

// IsReady returns TRUE if this connection is switched on and finished being set up
func (userConnection UserConnection) IsReady() bool {

	if userConnection.IsActive.IsFalse() {
		return false
	}

	// Tested as "is READY" rather than "is not RECONNECT", because a connection whose
	// credential works but whose setup never finished is still PENDING (D39).
	return userConnection.IsConfigured()
}

// IsConfigured returns TRUE if everything this connection needs has been installed at
// the remote service
func (userConnection UserConnection) IsConfigured() bool {
	return userConnection.StateID.Value() == UserConnectionStateReady
}

// NeedsSetup returns TRUE if this connection is not yet set up at the remote service
func (userConnection UserConnection) NeedsSetup() bool {
	return userConnection.StateID.Value() == UserConnectionStatePending
}

// NeedsReconnect returns TRUE if the remote service has rejected this connection's credentials
func (userConnection UserConnection) NeedsReconnect() bool {
	return userConnection.StateID.Value() == UserConnectionStateReconnect
}

// IsConnecting returns TRUE while the remote service has not yet answered for this
// connection's last save
func (userConnection UserConnection) IsConnecting() bool {

	if userConnection.IsActive.IsFalse() {
		return false
	}

	if userConnection.IsConfigured() {
		return false
	}

	// Every answer that leaves a connection unfinished explains itself, so silence means waiting
	return userConnection.StateMessage == ""
}

// HasWebhook returns TRUE if the remote service is delivering events back to this connection
func (userConnection UserConnection) HasWebhook() bool {
	return userConnection.Data.GetString(UserConnectionDataWebhookID) != ""
}

// Label returns a human-friendly name for the service this connection reaches
func (userConnection UserConnection) Label() string {

	switch userConnection.Type {

	case UserConnectionTypeMailchimp:
		return "Mailchimp"
	}

	return userConnection.Type
}

// Icon returns the name of the icon that represents this connection's service
func (userConnection UserConnection) Icon() string {

	switch userConnection.Type {

	case UserConnectionTypeMailchimp:
		return "email"
	}

	return "cloud"
}

/******************************************
 * AccessLister Interface
 ******************************************/

// State returns the current state of this UserConnection.
// It is part of the AccessLister interface
func (userConnection *UserConnection) State() string {
	return "default"
}

// IsAuthor returns TRUE if the provided UserID is the author of this UserConnection.
// It is part of the AccessLister interface
func (userConnection *UserConnection) IsAuthor(_ primitive.ObjectID) bool {
	return false
}

// IsMyself returns TRUE if this object directly represents the provided UserID.
// It is part of the AccessLister interface
func (userConnection *UserConnection) IsMyself(userID primitive.ObjectID) bool {
	return !userID.IsZero() && userConnection.UserID == userID
}

// RolesToGroupIDs returns a slice of Group IDs that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (userConnection *UserConnection) RolesToGroupIDs(roleIDs ...string) Permissions {
	return defaultRolesToGroupIDs(userConnection.UserID, roleIDs...)
}

// RolesToPrivilegeIDs returns a slice of Privileges that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (userConnection *UserConnection) RolesToPrivilegeIDs(_ ...string) Permissions {
	return NewPermissions()
}
