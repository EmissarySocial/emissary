package model

import (
	"time"

	"github.com/benpate/data/journal"
	"github.com/benpate/toot/object"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Rule represents many kinds of filters that are applied to messages before they are added into a User's inbox
type Rule struct {
	RuleID          primitive.ObjectID `json:"ruleId"          bson:"_id"`                       // Unique identifier of this Rule
	UserID          primitive.ObjectID `json:"userId"          bson:"userId"`                    // Unique identifier of the User who owns this Rule
	FollowingID     primitive.ObjectID `json:"followingId"     bson:"followingId"`               // Unique identifier of the Following record that created this Rule.  If Zero, then this rule was created by the user.
	FollowingLabel  string             `json:"followingLabel"  bson:"followingLabel"`            // Label of the Following record that created this Rule.
	Type            string             `json:"type"            bson:"type"`                      // Type of Rule (e.g. "ACTOR", "DOMAIN", "TAG")
	Action          string             `json:"action"          bson:"action"`                    // Action to take when this rule is triggered (e.g. "BLOCK", "MUTE", "LABEL")
	Label           string             `json:"label"           bson:"label"`                     // Human-friendly label to add to messages
	Trigger         string             `json:"trigger"         bson:"trigger"`                   // Parameter for this rule type)
	MatchKey        string             `json:"matchKey"        bson:"matchKey"`                  // Derived "<TYPE>:<normalized trigger>" -- the indexed key that a matching document also produces. Computed in Save from Type+Trigger; NEVER set from a form (see RuleSchema).
	RemoteID        string             `json:"remoteId"        bson:"remoteId,omitempty"`        // Canonical id (URL) of the remote moderation entry this Rule was imported from (P7-3). "" = created locally. Server-set only -- NEVER in RuleSchema.
	ReasonCode      string             `json:"reasonCode"      bson:"reasonCode"`                // Optional code to identify the reason for this rule (e.g. "SPAM", "NSFW", "SENSITIVE")
	Summary         string             `json:"summary"         bson:"summary"`                   // Optional comment describing why this rule exists
	IsPublic        bool               `json:"isPublic"        bson:"isPublic"`                  // If TRUE, this record is visible publicly
	PublishDate     int64              `json:"publishDate"     bson:"publishDate"`               // Unix epoch SECONDS when this rule was published to followers (0 = unpublished)
	PublishedAction string             `json:"publishedAction" bson:"publishedAction,omitempty"` // The Action as LAST PUBLISHED (D15/P7-2): retractions embed this, never the live Action, which may have changed since. "" = never published (or retracted). Server-set only -- NEVER in RuleSchema.
	ExpireDate      int64              `json:"expireDate"      bson:"expireDate"`                // Unix epoch SECONDS when this rule expires and becomes inert (0 = never)

	journal.Journal `json:"-" bson:",inline"`
}

// NewRule returns a fully initialized Rule, defaulting to a private "mute this actor" rule
func NewRule() Rule {
	return Rule{
		RuleID:   primitive.NewObjectID(),
		Type:     RuleTypeActor,
		Action:   RuleActionMute,
		IsPublic: false,
	}
}

/******************************************
 * data.Object Interface
 ******************************************/

// ID returns the primary key of this Rule, as a string
func (rule Rule) ID() string {
	return rule.RuleID.Hex()
}

// Fields returns the database fields required to populate a Rule
func (rule Rule) Fields() []string {
	return []string{
		"_id",
		"userId",
		"followingId",
		"type",
		"action",
		"label",
		"trigger",
		"reasonCode",
		"summary",
		"isPublic",
	}
}

/******************************************
 * AccessLister Interface
 ******************************************/

// State returns the current state of this Rule.
// It is part of the AccessLister interface
func (rule *Rule) State() string {
	return "default"
}

// IsAuthor returns TRUE if the provided RuleID the author of this Rule
// It is part of the AccessLister interface
func (rule *Rule) IsAuthor(authorID primitive.ObjectID) bool {
	return false
}

// IsMyself returns TRUE if this object directly represents the provided RuleID
// It is part of the AccessLister interface
func (rule *Rule) IsMyself(userID primitive.ObjectID) bool {
	return !userID.IsZero() && userID == rule.UserID
}

// RolesToGroupIDs returns a slice of Group IDs that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (rule *Rule) RolesToGroupIDs(roleIDs ...string) Permissions {
	return defaultRolesToGroupIDs(rule.UserID, roleIDs...)
}

// RolesToPrivilegeIDs returns a slice of Privileges that grant access to any of the requested roles
// It is part of the AccessLister interface
func (rule *Rule) RolesToPrivilegeIDs(roleIDs ...string) Permissions {
	return NewPermissions()
}

/******************************************
 * Mastodon API Methods
 ******************************************/

// Toot returns this Rule as its Mastodon API equivalent
//
// RULE: Blocking and Muting each reflect this Rule's own Action, never both at once.
func (rule Rule) Toot() object.Relationship {

	// RULE: An expired Rule is inert, so a mute that has run out no longer reads as muting
	active := !rule.IsDeleted() && !rule.IsExpired(time.Now().Unix())

	return object.Relationship{
		ID:       rule.Trigger,
		Blocking: active && rule.Action == RuleActionBlock,
		Muting:   active && rule.Action == RuleActionMute,
	}
}

// IsExpired returns TRUE if this Rule has an ExpireDate that has passed at now (Unix seconds)
func (rule Rule) IsExpired(now int64) bool {
	return rule.ExpireDate > 0 && rule.ExpireDate < now
}

// GetRank returns the "Rank" of this object, which is its CreateDate
func (rule Rule) GetRank() int64 {
	return rule.CreateDate
}

// Origin returns a string that identifies the origin of this Rule. (DOMAIN, REMOTE, or USER)
func (rule Rule) Origin() string {

	if rule.OriginAdmin() {
		return RuleOriginAdmin
	}

	if rule.OriginRemote() {
		return RuleOriginRemote
	}

	return RuleOriginUser
}

// OriginAdmin returns TRUE if this Rule was created by a Domain administrator.
func (rule Rule) OriginAdmin() bool {
	return rule.UserID.IsZero()
}

// OriginRemote returns TRUE if this Rule was created by a Following record.
func (rule Rule) OriginRemote() bool {
	return !rule.FollowingID.IsZero()
}

// OriginUser returns TRUE if this Rule was created by the User.
func (rule Rule) OriginUser() bool {

	// A server-wide Rule belongs to the administrator, never to a User
	return !rule.OriginAdmin() && rule.FollowingID.IsZero()
}
