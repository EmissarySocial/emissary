package model

import (
	"math"
	"testing"

	"github.com/benpate/data/journal"
	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestRuleSchema returns the rosetta schema that describes a TestRule
func TestRuleSchema(t *testing.T) {

	block := NewRule()
	s := schema.New(RuleSchema())

	table := []tableTestItem{
		{"ruleId", "123456781234567812345678", nil},
		{"userId", "876543218765432187654321", nil},
		{"followingLabel", "Hoo boy", nil},
		{"type", "ACTOR", nil},
		{"action", "LABEL", nil},
		{"label", "LABEL", nil},
		{"trigger", "TRIGGER", nil},
		{"summary", "COMMENT", nil},
		{"isPublic", "true", true},
		{"publishDate", int64(1234567890), nil},
		{"reasonCode", "SPAM", nil},
	}

	tableTest_Schema(t, &s, &block, table)
}

// TestRuleSchema_NoForgeableFields confirms the two machinery fields cannot be written through the
// schema: `followingId` (which would forge a Rule's origin -- D9) and `matchKey` (which would let a
// form desync the match key from the Trigger). Both are set only by trusted server code.
func TestRuleSchema_NoForgeableFields(t *testing.T) {

	rule := NewRule()
	s := schema.New(RuleSchema())

	require.Error(t, s.Set(&rule, "followingId", "876543218765432187654321"))
	require.True(t, rule.FollowingID.IsZero(), "followingId must not be settable via the schema")

	require.Error(t, s.Set(&rule, "matchKey", "ACTOR:https://evil.example/@forged"))
	require.Equal(t, "", rule.MatchKey, "matchKey must not be settable via the schema")
}

// TestRuleSchema_LabelRequiredForLabelAction confirms that a LABEL rule cannot validate with empty
// label text: such a rule matches documents but annotates nothing (LabelSet skips empty labels), so
// it would look active while doing nothing. MUTE and BLOCK rules keep the label optional.
func TestRuleSchema_LabelRequiredForLabelAction(t *testing.T) {

	s := schema.New(RuleSchema())

	// A LABEL rule with no label text is refused
	rule := NewRule()
	rule.Trigger = "@person@other.server"
	rule.Action = RuleActionLabel

	err := s.Validate(&rule)
	require.Error(t, err)

	// The same rule with label text is accepted
	rule.Label = "QA flagged"
	err = s.Validate(&rule)
	require.Nil(t, err)

	// MUTE and BLOCK rules validate without a label
	for _, action := range []string{RuleActionMute, RuleActionBlock} {
		rule := NewRule()
		rule.Trigger = "@person@other.server"
		rule.Action = action

		err := s.Validate(&rule)
		require.Nil(t, err)
	}
}

// TestRuleSchema_ActionCanBeCleared confirms that a form can write an empty action, which is
// how the Allow button tells the actor-rule pipeline to delete a Rule.
func TestRuleSchema_ActionCanBeCleared(t *testing.T) {

	rule := NewRule()
	rule.Action = RuleActionMute
	s := schema.New(RuleSchema())

	require.NoError(t, s.Set(&rule, "action", ""))
	require.Empty(t, rule.Action)

	// An action nobody defined is still refused
	require.Error(t, s.Set(&rule, "action", "WAT"))
}

// TestNewRule confirms a new Rule is a private ACTOR/MUTE rule with a fresh ID.
func TestNewRule(t *testing.T) {

	first := NewRule()
	second := NewRule()

	require.False(t, first.RuleID.IsZero())
	require.NotEqual(t, first.RuleID, second.RuleID)
	require.Equal(t, RuleTypeActor, first.Type)
	require.Equal(t, RuleActionMute, first.Action)
	require.False(t, first.IsPublic)
	require.True(t, first.UserID.IsZero())
	require.True(t, first.FollowingID.IsZero())
	require.Zero(t, first.PublishDate)
	require.Zero(t, first.ExpireDate)
}

// TestRule_ID confirms ID returns the hex form of the RuleID.
func TestRule_ID(t *testing.T) {
	require.Equal(t, "0123456789abcdef01234567", Rule{RuleID: objectID("0123456789abcdef01234567")}.ID())
	require.Equal(t, "000000000000000000000000", Rule{}.ID())
}

// TestRule_Fields pins the projection used when rules are listed.
func TestRule_Fields(t *testing.T) {
	require.Equal(t,
		[]string{"_id", "userId", "followingId", "type", "action", "label", "trigger", "reasonCode", "summary", "isPublic"},
		Rule{}.Fields())
}

// TestRule_AccessLister confirms a Rule has one state, no author, and belongs only to its owner.
func TestRule_AccessLister(t *testing.T) {

	ownerID := objectID("0123456789abcdef01234567")
	rule := Rule{UserID: ownerID}

	require.Equal(t, "default", rule.State())

	require.False(t, rule.IsAuthor(ownerID))
	require.False(t, rule.IsAuthor(primitive.NilObjectID))

	require.True(t, rule.IsMyself(ownerID))
	require.False(t, rule.IsMyself(primitive.NewObjectID()))
	require.False(t, rule.IsMyself(primitive.NilObjectID))

	// A zero ID never matches, even on an admin rule whose owner is also zero
	adminRule := Rule{}
	require.False(t, adminRule.IsMyself(primitive.NilObjectID))
}

// TestRule_RolesToGroupIDs confirms magic roles map to their groups and the owner stands in for "self" and "author".
func TestRule_RolesToGroupIDs(t *testing.T) {

	ownerID := objectID("0123456789abcdef01234567")
	rule := Rule{UserID: ownerID}

	require.Equal(t, Permissions{}, rule.RolesToGroupIDs())
	require.Equal(t, Permissions{MagicGroupIDAnonymous}, rule.RolesToGroupIDs(MagicRoleAnonymous))
	require.Equal(t, Permissions{MagicGroupIDAuthenticated}, rule.RolesToGroupIDs(MagicRoleAuthenticated))
	require.Equal(t, Permissions{ownerID}, rule.RolesToGroupIDs(MagicRoleMyself))
	require.Equal(t, Permissions{ownerID}, rule.RolesToGroupIDs(MagicRoleAuthor))
	require.Equal(t, Permissions{}, rule.RolesToGroupIDs(MagicRoleOwner, "editor", ""))
	require.Equal(t,
		Permissions{MagicGroupIDAnonymous, ownerID, MagicGroupIDAuthenticated, ownerID},
		rule.RolesToGroupIDs(MagicRoleAnonymous, MagicRoleMyself, "unknown", MagicRoleAuthenticated, MagicRoleAuthor))

	// An admin rule has no owner, so "self" and "author" add nothing
	adminRule := Rule{}
	require.Equal(t, Permissions{}, adminRule.RolesToGroupIDs(MagicRoleMyself, MagicRoleAuthor))
}

// TestRule_RolesToPrivilegeIDs confirms a Rule never grants access through privileges.
func TestRule_RolesToPrivilegeIDs(t *testing.T) {
	rule := Rule{UserID: primitive.NewObjectID()}
	require.Empty(t, rule.RolesToPrivilegeIDs())
	require.Empty(t, rule.RolesToPrivilegeIDs(MagicRoleAnonymous, MagicRoleMyself, "editor"))
}

// TestRule_Toot confirms the relationship reports blocking or muting only for a live rule of that action.
func TestRule_Toot(t *testing.T) {

	// check defines one rule and the relationship flags expected from it
	check := func(name string, rule Rule, wantBlocking bool, wantMuting bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			relationship := rule.Toot()
			require.Equal(t, rule.Trigger, relationship.ID)
			require.Equal(t, wantBlocking, relationship.Blocking)
			require.Equal(t, wantMuting, relationship.Muting)
		})
	}

	deleted := journal.Journal{DeleteDate: 1}

	check("a block", Rule{Trigger: "https://example.com/@a", Action: RuleActionBlock}, true, false)
	check("a mute", Rule{Trigger: "https://example.com/@a", Action: RuleActionMute}, false, true)
	check("a label is neither", Rule{Trigger: "https://example.com/@a", Action: RuleActionLabel}, false, false)
	check("an empty action is neither", Rule{Trigger: "example.com"}, false, false)
	check("a lower case action is neither", Rule{Trigger: "example.com", Action: "block"}, false, false)
	check("a deleted block is not blocking", Rule{Trigger: "x", Action: RuleActionBlock, Journal: deleted}, false, false)
	check("a deleted mute is not muting", Rule{Trigger: "x", Action: RuleActionMute, Journal: deleted}, false, false)
	check("the zero value", Rule{}, false, false)

	// An expired rule is inert
	check("an expired block is not blocking", Rule{Trigger: "x", Action: RuleActionBlock, ExpireDate: 1}, false, false)
	check("an expired mute is not muting", Rule{Trigger: "x", Action: RuleActionMute, ExpireDate: 1}, false, false)
	check("a block that has not expired yet", Rule{Trigger: "x", Action: RuleActionBlock, ExpireDate: math.MaxInt64}, true, false)
}

// TestRule_GetRank confirms the rank is the create date, in milliseconds.
func TestRule_GetRank(t *testing.T) {
	require.Equal(t, int64(1_700_000_000_123), Rule{Journal: journal.Journal{CreateDate: 1_700_000_000_123}}.GetRank())
	require.Zero(t, Rule{}.GetRank())
}

// TestRule_Origin confirms the tier: no owner is ADMIN, then a Following makes it REMOTE, otherwise USER.
func TestRule_Origin(t *testing.T) {

	// check defines one rule and the origin flags expected from it
	check := func(name string, rule Rule, wantOrigin string, wantAdmin bool, wantRemote bool, wantUser bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, wantOrigin, rule.Origin())
			require.Equal(t, wantAdmin, rule.OriginAdmin())
			require.Equal(t, wantRemote, rule.OriginRemote())
			require.Equal(t, wantUser, rule.OriginUser())
		})
	}

	userID := primitive.NewObjectID()
	followingID := primitive.NewObjectID()

	check("a user's own rule", Rule{UserID: userID}, RuleOriginUser, false, false, true)
	check("a rule imported from a Following", Rule{UserID: userID, FollowingID: followingID}, RuleOriginRemote, false, true, false)

	// An ownerless rule is never a User's, but one with a Following satisfies OriginRemote too
	check("an ownerless rule", Rule{}, RuleOriginAdmin, true, false, false)
	check("an ownerless rule with a Following is still ADMIN", Rule{FollowingID: followingID}, RuleOriginAdmin, true, true, false)
}
