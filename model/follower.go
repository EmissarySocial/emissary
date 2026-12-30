package model

import (
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data/journal"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Follower is a person or service that has subscribed to a User, Stream, or SearchQuery
type Follower struct {
	FollowerID primitive.ObjectID `json:"followerId" bson:"_id"`        // Unique identifier for this Follower
	ParentType string             `json:"type"       bson:"type"`       // Type of record being followed (e.g. "User", "Stream", or "Search")
	ParentID   primitive.ObjectID `json:"parentId"   bson:"parentId"`   // Unique identifier for the Stream that is being followed (including user's outboxes)
	StateID    string             `json:"stateId"    bson:"stateId"`    // Unique identifier for the State of this Follower ("ACTIVE", "PENDING")
	Method     string             `json:"method"     bson:"method"`     // Method of follower (e.g. "POLL", "ACTIVITYPUB", "EMAIL")
	Format     string             `json:"format"     bson:"format"`     // Format of the data being followed (e.g. "ATOM", "HTML", "JSON", "RSS", "XML")
	Actor      PersonLink         `json:"actor"      bson:"actor"`      // Person who is follower the User
	Data       mapof.Any          `json:"data"       bson:"data"`       // Additional data about this Follower that depends on the follow method
	ExpireDate int64              `json:"expireDate" bson:"expireDate"` // Unix timestamp (in seconds) when this follower will be automatically purged.

	journal.Journal `json:"-" bson:",inline"`
}

// NewFollower returns a fully initialized Follower, in the PENDING state
func NewFollower() Follower {
	return Follower{
		FollowerID: primitive.NewObjectID(),
		Data:       make(mapof.Any),
		StateID:    FollowerStatePending,
	}
}

/******************************************
 * data.Object Interface
 ******************************************/

// ID returns the primary key of this Follower, as a string
func (follower *Follower) ID() string {
	return follower.FollowerID.Hex()
}

/******************************************
 * AccessLister Interface
 ******************************************/

// State returns the current state of this Follower.
// It is part of the AccessLister interface
func (follower *Follower) State() string {
	return "default"
}

// IsAuthor returns TRUE if the provided UserID the author of this Follower
// It is part of the AccessLister interface
func (follower *Follower) IsAuthor(authorID primitive.ObjectID) bool {
	return false
}

// IsMyself returns TRUE if this object directly represents the provided UserID
// It is part of the AccessLister interface
func (follower *Follower) IsMyself(userID primitive.ObjectID) bool {
	if follower.ParentType == FollowerTypeUser {
		return !userID.IsZero() && follower.ParentID == userID
	}

	return false
}

// RolesToGroupIDs returns a slice of Group IDs that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (follower *Follower) RolesToGroupIDs(roleIDs ...string) Permissions {
	return defaultRolesToGroupIDs(follower.ParentID, roleIDs...)
}

// RolesToPrivilegeIDs returns a slice of Privileges that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (follower *Follower) RolesToPrivilegeIDs(roleIDs ...string) Permissions {
	return NewPermissions()
}

/******************************************
 * Other Calculations
 ******************************************/

func (follower Follower) MethodLabel() string {

	switch follower.Method {

	case FollowerMethodActivityPub:
		return "ActivityPub"

	case FollowerMethodEmail:
		return "Email"
	}

	return "??"
}

// IsActive returns TRUE if this Follower is in the ACTIVE state, which an email Follower
// reaches by clicking the link in its confirmation email
func (follower Follower) IsActive() bool {
	return follower.StateID == FollowerStateActive
}

// IsUnconfirmed returns TRUE if this Follower must still confirm their subscription, which
// includes one that was imported from another server
func (follower Follower) IsUnconfirmed() bool {

	switch follower.StateID {

	case FollowerStatePending, FollowerStateImportPending:
		return true
	}

	return false
}

// ParentURL returns the URL of the parent object that this Follower is following.
func (follower Follower) ParentURL(host string) string {

	if follower.ParentType == FollowerTypeUser {
		return host + "/@" + follower.ParentID.Hex()
	}

	return host + "/" + follower.ParentID.Hex()
}

// UnsubscribeLink returns the URL where an email Follower unsubscribes.
//
// RULE: The link is built for every Follower, including methods that will never receive one.
// Withholding the string would look like an authorization check without being one -- the URL is
// public, and anyone can type it.  The actual gate is service.Follower.LoadBySecret, which loads
// EMAIL-method records only, and only for a caller who already holds the secret.
func (follower Follower) UnsubscribeLink(host string) string {
	// The literal key and the plaintext value are both deliberate; see AGENTS.md
	return follower.ParentURL(host) + "/follower-unsubscribe?followerId=" + follower.FollowerID.Hex() + "&secret=" + follower.Data.GetString("secret")
}

// UnsubscribeLinkWithBrackets returns the unsubscribe URL inside the angle brackets that RFC 2369
// requires of a List-Unsubscribe header.  It is derived from UnsubscribeLink so that the two can
// never disagree about the URL itself.
func (follower Follower) UnsubscribeLinkWithBrackets(host string) string {
	return "<" + follower.UnsubscribeLink(host) + ">"
}

/******************************************
 * ActivityPub Methods
 ******************************************/

// ActivityPubURL returns the ActivityPub URL of this Follower
func (follower Follower) ActivityPubURL() string {
	return follower.Actor.ProfileURL
}

// GetJSONLD returns this Follower as a JSON-LD document
func (follower Follower) GetJSONLD() mapof.Any {

	return mapof.Any{
		vocab.PropertyID:   follower.Actor.ProfileURL,
		vocab.PropertyName: follower.Actor.Name,
	}
}
