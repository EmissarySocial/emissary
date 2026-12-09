package service

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	querysync "github.com/EmissarySocial/emissary/queries/sync"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests run the Rule lookups against the local replica set, with the indexes a server builds,
// because a User's unblock reaching the Domain's Rule depends on the index's scan order (BUG-310).

// lookupHandle and lookupCanonical are one remote actor, as typed and as resolved
const (
	lookupHandle    = "@troll@evil.example"
	lookupCanonical = "https://evil.example/users/troll"
)

/******************************************
 * LoadByMatchKey
 ******************************************/

// TestRuleLookup_LoadByMatchKey_SkipsDomainRule confirms that a User with no Rule of their own for a
// key is never handed the Domain's Rule for it, whatever the Rule's type
func TestRuleLookup_LoadByMatchKey_SkipsDomainRule(t *testing.T) {

	session := newRuleLookupSession(t)
	service := newRuleLookupService()
	userID := primitive.NewObjectID()

	requireSkipped := func(ruleType string, trigger string) {
		t.Helper()

		domainRule := saveLookupRule(t, session, primitive.NilObjectID, ruleType, model.RuleActionBlock, trigger)

		rule := model.NewRule()
		err := service.LoadByMatchKey(session, userID, ruleType, trigger, &rule)

		require.True(t, derp.IsNotFound(err), "%s: expected NotFound, got %v", ruleType, err)
		require.True(t, isRuleStored(t, session, domainRule.RuleID), "%s: the Domain's Rule must remain", ruleType)
	}

	requireSkipped(model.RuleTypeActor, lookupCanonical)
	requireSkipped(model.RuleTypeDomain, "evil.example")
	requireSkipped(model.RuleTypeTag, "politics")
}

// TestRuleLookup_LoadByMatchKey_PrefersOwnRule confirms that a User who has a Rule of their own for a
// key gets that Rule, even though the index reaches the Domain's zero userId first
func TestRuleLookup_LoadByMatchKey_PrefersOwnRule(t *testing.T) {

	session := newRuleLookupSession(t)
	service := newRuleLookupService()
	userID := primitive.NewObjectID()

	// The User's Rule is stored first, so a wrong answer cannot be blamed on insertion order
	ownRule := saveLookupRule(t, session, userID, model.RuleTypeActor, model.RuleActionBlock, lookupCanonical)
	domainRule := saveLookupRule(t, session, primitive.NilObjectID, model.RuleTypeActor, model.RuleActionBlock, lookupCanonical)

	rule := model.NewRule()
	require.NoError(t, service.LoadByMatchKey(session, userID, model.RuleTypeActor, lookupCanonical, &rule))

	require.Equal(t, ownRule.RuleID, rule.RuleID)
	require.Equal(t, userID, rule.UserID)
	require.NotEqual(t, domainRule.RuleID, rule.RuleID)
}

/******************************************
 * LoadByID
 ******************************************/

// TestRuleLookup_LoadByID_OwnRulesOnly confirms that LoadByID returns the User's own Rule and refuses
// the Domain's and another User's, which is what keeps the filters API off server-wide hashtag Rules
func TestRuleLookup_LoadByID_OwnRulesOnly(t *testing.T) {

	session := newRuleLookupSession(t)
	service := newRuleLookupService()
	userID := primitive.NewObjectID()

	ownRule := saveLookupRule(t, session, userID, model.RuleTypeTag, model.RuleActionMute, "spoilers")
	domainTagRule := saveLookupRule(t, session, primitive.NilObjectID, model.RuleTypeTag, model.RuleActionMute, "politics")
	domainActorRule := saveLookupRule(t, session, primitive.NilObjectID, model.RuleTypeActor, model.RuleActionBlock, lookupCanonical)
	otherRule := saveLookupRule(t, session, primitive.NewObjectID(), model.RuleTypeTag, model.RuleActionMute, "cats")

	// The User's own Rule loads
	rule := model.NewRule()
	require.NoError(t, service.LoadByID(session, userID, ownRule.RuleID, &rule))
	require.Equal(t, ownRule.RuleID, rule.RuleID)

	// Nobody else's does
	for _, ruleID := range []primitive.ObjectID{domainTagRule.RuleID, domainActorRule.RuleID, otherRule.RuleID} {
		rule := model.NewRule()
		err := service.LoadByID(session, userID, ruleID, &rule)
		require.True(t, derp.IsNotFound(err), "rule %s: expected NotFound, got %v", ruleID.Hex(), err)
	}
}

/******************************************
 * BlockActor and UnblockActor
 ******************************************/

// TestRuleLookup_UnblockActor_LeavesDomainBlock confirms that unblocking an actor whom only the Domain
// blocks changes nothing, as the Bluesky bridge does for every User who turns it on
func TestRuleLookup_UnblockActor_LeavesDomainBlock(t *testing.T) {

	session := newRuleLookupSession(t)
	service := newRuleLookupService()
	userID := primitive.NewObjectID()

	domainRule := saveLookupRule(t, session, primitive.NilObjectID, model.RuleTypeActor, model.RuleActionBlock, lookupCanonical)

	require.NoError(t, service.UnblockActor(session, userID, lookupHandle))
	require.True(t, isRuleStored(t, session, domainRule.RuleID))
}

// TestRuleLookup_UnblockActor_DeletesOwnBlockOnly confirms that when the User and the Domain both block
// an actor, the User's unblock deletes the User's Rule and leaves the Domain's
func TestRuleLookup_UnblockActor_DeletesOwnBlockOnly(t *testing.T) {

	session := newRuleLookupSession(t)
	service := newRuleLookupService()
	userID := primitive.NewObjectID()

	ownRule := saveLookupRule(t, session, userID, model.RuleTypeActor, model.RuleActionBlock, lookupCanonical)
	domainRule := saveLookupRule(t, session, primitive.NilObjectID, model.RuleTypeActor, model.RuleActionBlock, lookupCanonical)

	require.NoError(t, service.UnblockActor(session, userID, lookupHandle))
	require.False(t, isRuleStored(t, session, ownRule.RuleID), "the User's own Rule must be deleted")
	require.True(t, isRuleStored(t, session, domainRule.RuleID), "the Domain's Rule must remain")
}

// TestRuleLookup_BlockActor_AddsOwnBlockBesideDomainBlock confirms that a User can block an actor the
// Domain already blocks, so their block outlives the Domain's
func TestRuleLookup_BlockActor_AddsOwnBlockBesideDomainBlock(t *testing.T) {

	session := newRuleLookupSession(t)
	service := newRuleLookupService()
	userID := primitive.NewObjectID()

	domainRule := saveLookupRule(t, session, primitive.NilObjectID, model.RuleTypeActor, model.RuleActionBlock, lookupCanonical)

	require.NoError(t, service.BlockActor(session, userID, lookupHandle, "test"))

	// The User now has a BLOCK of their own, keyed on the canonical actor
	rule := model.NewRule()
	require.NoError(t, service.LoadByMatchKey(session, userID, model.RuleTypeActor, lookupCanonical, &rule))
	require.Equal(t, userID, rule.UserID)
	require.Equal(t, model.RuleActionBlock, rule.Action)
	require.NotEqual(t, domainRule.RuleID, rule.RuleID)
	require.True(t, isRuleStored(t, session, domainRule.RuleID))
}

/******************************************
 * Helpers
 ******************************************/

// newRuleLookupSession returns a session on a throwaway replica-set database with the Rule indexes built
func newRuleLookupSession(t *testing.T) data.Session {

	t.Helper()

	database := newDomainTestDatabase(t)
	require.NoError(t, querysync.Rule(context.Background(), database))

	session, err := mongodb.NewServer(database).Session(t.Context())
	require.NoError(t, err)

	return session
}

// newRuleLookupService returns a Rule service that resolves lookupHandle to lookupCanonical and can save Rules
func newRuleLookupService() *Rule {
	service := NewRule()
	service.activityStreamService = &fakeActorLoader{result: lookupCanonical}
	service.userService = &User{}
	return &service
}

// saveLookupRule stores a Rule directly, with its MatchKey derived as Save derives it
func saveLookupRule(t *testing.T, session data.Session, userID primitive.ObjectID, ruleType string, action string, trigger string) model.Rule {

	t.Helper()

	rule := model.NewRule()
	rule.UserID = userID
	rule.Type = ruleType
	rule.Action = action
	rule.Trigger = trigger
	rule.MatchKey = model.RuleMatchKey(ruleType, trigger)

	require.NoError(t, session.Collection("Rule").Save(&rule, "test"))
	return rule
}

// isRuleStored reports whether the Rule collection still holds a record with the provided ID
func isRuleStored(t *testing.T, session data.Session, ruleID primitive.ObjectID) bool {

	t.Helper()

	rule := model.NewRule()
	err := session.Collection("Rule").Load(exp.Equal("_id", ruleID), &rule)

	if derp.IsNotFound(err) {
		return false
	}

	require.NoError(t, err)
	return true
}
