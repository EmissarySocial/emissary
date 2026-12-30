package service

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Untested Paths
 *
 * Save and Delete never publish or retract with
 * success here.  Outbox.Save starts a goroutine
 * that, a second later, loads the published object
 * through the real client stack, which would reach
 * the network.  So these tests give the Outbox no
 * usable master key, and its first step fails.
 * The three statements that follow a successful
 * publish, republish, or retraction stay untested.
 ******************************************/

// svcaActorLoader is an actorLoader that resolves the addresses it is given, and refuses every other
type svcaActorLoader map[string]string

// GetActor returns a document whose id is the canonical address, or a NotFound error
func (loader svcaActorLoader) GetActor(address string) (streams.Document, error) {

	canonical, exists := loader[address]

	if !exists {
		return streams.NilDocument(), derp.NotFound("service.svcaActorLoader", "Actor not found", address)
	}

	return svcaDocument(mapof.Any{vocab.PropertyID: canonical}), nil
}

// svcaRuleTest contains a Rule service, its session, and a stored User who owns the rules
type svcaRuleTest struct {
	service *Rule
	session svcaSession
	userID  primitive.ObjectID
}

// svcaRuleActor is the canonical address of the actor these tests write rules against
const svcaRuleActor = "https://remote.example/@bob"

// newSvcaRuleTest returns a Rule service on a real MongoDB, whose Outbox can sign nothing
func newSvcaRuleTest(t *testing.T) svcaRuleTest {

	t.Helper()

	const host = "https://example.com"
	session := svcaMongo(t)

	// With no master key, loading a signing key fails, so nothing is ever published
	userService := &User{keyService: &EncryptionKey{}, host: host}

	service := &Rule{
		activityStreamService: svcaActorLoader{
			svcaRuleActor:         svcaRuleActor,
			"@bob@remote.example": svcaRuleActor,
		},
		outboxService:          &Outbox{userService: userService, host: host},
		ruleSuppressionService: &RuleSuppression{},
		userService:            userService,
		host:                   host,
	}

	// The owner is stored directly, so that the denormalized rule count has somewhere to go
	owner := model.NewUser()
	require.NoError(t, session.Collection("User").Save(&owner, "test setup"))

	return svcaRuleTest{service: service, session: session, userID: owner.UserID}
}

// rule returns an unsaved Rule of this test's User
func (test svcaRuleTest) rule(ruleType string, action string, trigger string) model.Rule {

	rule := model.NewRule()
	rule.UserID = test.userID
	rule.Type = ruleType
	rule.Action = action
	rule.Trigger = trigger

	if action == model.RuleActionLabel {
		rule.Label = "Careful"
	}

	return rule
}

// store writes a Rule straight into the collection, with the MatchKey that Save would derive
func (test svcaRuleTest) store(t *testing.T, rule model.Rule) model.Rule {
	t.Helper()
	rule.MatchKey = model.RuleMatchKey(rule.Type, rule.Trigger)
	require.NoError(t, test.session.Collection("Rule").Save(&rule, "test setup"))
	return rule
}

// ruleCount runs the recount that follows a commit, and returns the rule count stored on this test's User
func (test svcaRuleTest) ruleCount(t *testing.T) int {
	t.Helper()
	require.NoError(t, test.service.userService.Recount(test.session, test.userID))
	user := model.NewUser()
	require.NoError(t, test.session.Collection("User").Load(exp.Equal("_id", test.userID), &user))
	return user.RuleCount
}

// stored returns every Rule in the collection, deleted or not
func (test svcaRuleTest) stored(t *testing.T) []model.Rule {
	t.Helper()
	result := make([]model.Rule, 0)
	require.NoError(t, test.session.Collection("Rule").Query(&result, exp.All(), option.SortAsc("createDate")))
	return result
}

// svcaRuleTriggers returns the trigger of each Rule, in order
func svcaRuleTriggers(rules []model.Rule) []string {

	result := make([]string, 0, len(rules))

	for _, rule := range rules {
		result = append(result, rule.Trigger)
	}

	return result
}

// TestRule_Lifecycle verifies that Refresh takes every dependency from the Factory
func TestRule_Lifecycle(t *testing.T) {

	factory := svcaFactory("social.example")
	service := NewRule()

	service.Refresh(factory)
	service.Close()

	require.Equal(t, factory.ActivityStream(), service.activityStreamService)
	require.Same(t, factory.ImportItem(), service.importItemService)
	require.Same(t, factory.Outbox(), service.outboxService)
	require.Same(t, factory.RuleSuppression(), service.ruleSuppressionService)
	require.Same(t, factory.User(), service.userService)
	require.Nil(t, service.queue)
	require.Equal(t, "https://social.example", service.host)
	require.NotNil(t, service.newSession)
}

// TestRule_Save verifies what a save stores, derives, and queues
func TestRule_Save(t *testing.T) {

	t.Run("a new MUTE rule is stored, counted, and queued for cleanup", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeActor, model.RuleActionMute, "@bob@remote.example")

		require.NoError(t, test.service.Save(test.session, &rule, "Created"))

		// The key is the canonical address, and the trigger stays as it was typed
		require.Equal(t, "ACTOR:"+svcaRuleActor, rule.MatchKey)
		require.Equal(t, "@bob@remote.example", rule.Trigger)
		require.Zero(t, rule.PublishDate)
		require.Empty(t, rule.PublishedAction)

		loaded := model.NewRule()
		require.NoError(t, test.service.LoadByID(test.session, test.userID, rule.RuleID, &loaded))
		require.Equal(t, rule.MatchKey, loaded.MatchKey)
		require.Equal(t, model.RuleActionMute, loaded.Action)
		require.Equal(t, 1, test.ruleCount(t))

		tasks := test.session.drainTasks()
		require.Len(t, tasks, 2)
		require.Equal(t, TaskRecountUser, tasks[0].Name)
		require.Equal(t, "Rule-Cleanup", tasks[1].Name)
		require.Equal(t, mapof.Any{
			"hostname":      "example.com",
			"userId":        test.userID.Hex(),
			"type":          model.RuleTypeActor,
			"matchKey":      "ACTOR:" + svcaRuleActor,
			"followingId":   primitive.NilObjectID.Hex(),
			"purgeAll":      false,
			"purgeNewsfeed": true,
			"restore":       false,
		}, tasks[1].Arguments)
	})

	t.Run("a LABEL rule queues no cleanup", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeTag, model.RuleActionLabel, "#Spoilers")

		require.NoError(t, test.service.Save(test.session, &rule, "Created"))
		require.Equal(t, "TAG:spoilers", rule.MatchKey)
		require.Equal(t, []string{TaskRecountUser}, test.session.taskNames())
	})

	t.Run("a DOMAIN rule is keyed by its bare hostname, with no lookup", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeDomain, model.RuleActionBlock, "https://Spam.Example/path")

		require.NoError(t, test.service.Save(test.session, &rule, "Created"))
		require.Equal(t, "DOMAIN:spam.example", rule.MatchKey)
		require.Equal(t, "https://Spam.Example/path", rule.Trigger)
		require.Equal(t, []string{TaskRecountUser, "Rule-Cleanup"}, test.session.taskNames())
	})

	t.Run("saving a rule again changes nothing, and queues only a recount", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeActor, model.RuleActionBlock, svcaRuleActor)
		require.NoError(t, test.service.Save(test.session, &rule, "Created"))
		test.session.drainTasks()

		require.NoError(t, test.service.Save(test.session, &rule, "Saved again"))
		require.Equal(t, []string{TaskRecountUser}, test.session.taskNames())
		require.Len(t, test.stored(t), 1)
		require.Equal(t, 1, test.ruleCount(t))
	})

	t.Run("changing BLOCK to MUTE queues a restore and a newsfeed purge", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeActor, model.RuleActionBlock, svcaRuleActor)
		require.NoError(t, test.service.Save(test.session, &rule, "Created"))
		test.session.drainTasks()

		rule.Action = model.RuleActionMute
		require.NoError(t, test.service.Save(test.session, &rule, "Softened"))

		tasks := test.session.drainTasks()
		require.Len(t, tasks, 2)
		require.Equal(t, false, tasks[1].Arguments["purgeAll"])
		require.Equal(t, true, tasks[1].Arguments["purgeNewsfeed"])
		require.Equal(t, true, tasks[1].Arguments["restore"])
	})

	t.Run("a second rule with the same key takes over the first rule's record", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		followingID := primitive.NewObjectID()

		first := test.rule(model.RuleTypeActor, model.RuleActionMute, svcaRuleActor)
		first.FollowingID = followingID
		first = test.store(t, first)

		// The same actor, typed as a handle this time
		second := test.rule(model.RuleTypeActor, model.RuleActionBlock, "@bob@remote.example")
		second.Summary = "Now blocked"
		second.IsPublic = true
		newID := second.RuleID

		require.NoError(t, test.service.Save(test.session, &second, "Created again"))

		// The incoming rule keeps its own settings, and adopts the stored identity and origin
		require.NotEqual(t, newID, second.RuleID)
		require.Equal(t, first.RuleID, second.RuleID)
		require.Equal(t, followingID, second.FollowingID)
		require.Equal(t, first.CreateDate, second.CreateDate)
		require.False(t, second.IsPublic, "a rule that came from a Following is never public")

		all := test.stored(t)
		require.Len(t, all, 1)
		require.Equal(t, model.RuleActionBlock, all[0].Action)
		require.Equal(t, "Now blocked", all[0].Summary)
		require.Equal(t, "@bob@remote.example", all[0].Trigger)
		require.Equal(t, 1, test.ruleCount(t))
		require.Equal(t, []string{TaskRecountUser, "Rule-Cleanup"}, test.session.taskNames())
	})

	t.Run("another User's rule with the same key is left alone", func(t *testing.T) {
		test := newSvcaRuleTest(t)

		theirs := test.rule(model.RuleTypeActor, model.RuleActionMute, svcaRuleActor)
		theirs.UserID = primitive.NewObjectID()
		theirs = test.store(t, theirs)

		mine := test.rule(model.RuleTypeActor, model.RuleActionBlock, svcaRuleActor)
		require.NoError(t, test.service.Save(test.session, &mine, "Created"))

		require.NotEqual(t, theirs.RuleID, mine.RuleID)
		require.Len(t, test.stored(t), 2)
	})

	t.Run("a published action sent by the caller is replaced by the stored one", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeActor, model.RuleActionBlock, svcaRuleActor)
		rule.PublishedAction = model.RuleActionMute

		require.NoError(t, test.service.Save(test.session, &rule, "Created"))
		require.Empty(t, rule.PublishedAction, "a new rule was never published")

		// A stored value is restored over whatever the caller sends
		stored := test.stored(t)[0]
		stored.PublishedAction = model.RuleActionBlock
		require.NoError(t, test.session.Collection("Rule").Save(&stored, "test setup"))

		rule.PublishedAction = ""
		require.NoError(t, test.service.Save(test.session, &rule, "Saved again"))
		require.Equal(t, model.RuleActionBlock, rule.PublishedAction)
	})

	t.Run("a User's public rule is stored as public, and never published", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeActor, model.RuleActionBlock, svcaRuleActor)
		rule.IsPublic = true

		require.NoError(t, test.service.Save(test.session, &rule, "Created"))
		require.True(t, rule.IsPublic)
		require.Zero(t, rule.PublishDate)
	})

	t.Run("a domain rule is stored with no owner, and counts for no one", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeDomain, model.RuleActionBlock, "spam.example")
		rule.UserID = primitive.NilObjectID

		require.NoError(t, test.service.Save(test.session, &rule, "Created"))
		require.Zero(t, test.ruleCount(t))

		loaded := model.NewRule()
		require.NoError(t, test.service.LoadServerWideByID(test.session, rule.RuleID, &loaded))
		require.Equal(t, "DOMAIN:spam.example", loaded.MatchKey)
	})
}

// TestRule_Save_Refusals verifies each rule that Save refuses, and that nothing is stored for it
func TestRule_Save_Refusals(t *testing.T) {

	// checkErr defines one change to a valid rule that Save must refuse
	checkErr := func(name string, mutate func(rule *model.Rule), wantCode int, wantMessage string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			test := newSvcaRuleTest(t)
			rule := test.rule(model.RuleTypeActor, model.RuleActionMute, svcaRuleActor)
			mutate(&rule)

			err := test.service.Save(test.session, &rule, "Created")
			require.Equal(t, wantCode, derp.ErrorCode(err))
			require.Equal(t, wantMessage, derp.Message(err))
			require.Empty(t, test.stored(t))
			require.Empty(t, test.session.taskNames())
			require.Zero(t, test.ruleCount(t))
		})
	}

	checkErr("no action", func(rule *model.Rule) { rule.Action = "" },
		http.StatusUnprocessableEntity, "Choose Label, Mute, or Block for this rule.")

	checkErr("an unknown action", func(rule *model.Rule) { rule.Action = "NUKE" },
		http.StatusUnprocessableEntity, "Validating Rule")

	checkErr("an unknown type", func(rule *model.Rule) { rule.Type = "PLANET" },
		http.StatusUnprocessableEntity, "Validating Rule")

	checkErr("no trigger", func(rule *model.Rule) { rule.Trigger = "" },
		http.StatusUnprocessableEntity, "Validating Rule")

	checkErr("a trigger over 256 characters", func(rule *model.Rule) { rule.Trigger = "https://remote.example/" + strings.Repeat("a", 256) },
		http.StatusUnprocessableEntity, "Validating Rule")

	checkErr("a LABEL rule with no label", func(rule *model.Rule) { rule.Action = model.RuleActionLabel },
		http.StatusUnprocessableEntity, "Validating Rule")

	checkErr("an actor that does not resolve", func(rule *model.Rule) { rule.Trigger = "@nobody@remote.example" },
		http.StatusUnprocessableEntity, "Resolving actor address")

	// A domain rule that is shared publicly must be published, and this Outbox can sign nothing
	checkErr("a public domain rule that cannot be published", func(rule *model.Rule) {
		rule.UserID = primitive.NilObjectID
		rule.Type = model.RuleTypeDomain
		rule.Action = model.RuleActionBlock
		rule.Trigger = "spam.example"
		rule.IsPublic = true
	}, http.StatusInternalServerError, "Publishing Rule")

	t.Run("a public domain rule that cannot be republished", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeDomain, model.RuleActionBlock, "spam.example")
		rule.UserID = primitive.NilObjectID
		rule.IsPublic = true
		rule.PublishDate = 1700000000
		rule = test.store(t, rule)

		err := test.service.Save(test.session, &rule, "Edited")
		require.Equal(t, "Republishing Rule", derp.Message(err))
		require.Equal(t, int64(1700000000), rule.PublishDate)
	})

	t.Run("a published domain rule that cannot be retracted", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeDomain, model.RuleActionBlock, "spam.example")
		rule.UserID = primitive.NilObjectID
		rule.PublishDate = 1700000000
		rule = test.store(t, rule)

		// The rule is no longer shared, and its published activity is still live
		err := test.service.Save(test.session, &rule, "Made private")
		require.Equal(t, "Unpublishing Rule", derp.Message(err))
		require.Equal(t, int64(1700000000), rule.PublishDate, "the publish date is kept until the retraction succeeds")
	})

	t.Run("a User's rule is never retracted, even with a publish date", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeActor, model.RuleActionMute, svcaRuleActor)
		rule.PublishDate = 1700000000

		require.NoError(t, test.service.Save(test.session, &rule, "Created"))
	})
}

// TestRule_Save_DatabaseErrors verifies that each database failure inside Save is wrapped and returned
func TestRule_Save_DatabaseErrors(t *testing.T) {

	// checkErr defines one failed method, and the message that Save wraps it in
	checkErr := func(name string, fault string, wantMessage string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			test := newSvcaRuleTest(t)
			rule := test.rule(model.RuleTypeActor, model.RuleActionMute, svcaRuleActor)

			err := test.service.Save(test.session.fail(fault), &rule, "Created")
			svcaRequireFault(t, err)
			require.Equal(t, "service.Rule.Save", derp.Location(err))
			require.Equal(t, wantMessage, derp.Message(err))
			require.Empty(t, test.session.taskNames())
		})
	}

	checkErr("a failed lookup of a duplicate", "Rule.Load", "Reconciling duplicate Rule")
	checkErr("a failed save", "Rule.Save", "Saving Rule")

	t.Run("a failed rule count, outside a transaction", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeActor, model.RuleActionMute, svcaRuleActor)

		err := test.service.Save(svcaPlainSession{test.session.fail("Rule.Count")}, &rule, "Created")
		svcaRequireFault(t, err)
		require.Equal(t, "service.Rule.Save", derp.Location(err))
		require.Equal(t, "Calculating rule count", derp.Message(err))
	})

	t.Run("a failed read of the stored rule is reported, and the rule is saved as new", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeActor, model.RuleActionMute, svcaRuleActor)

		// The first load looks for a duplicate, and the second reads the stored rule
		test.session.failWith("Rule.Load", errSvcaFault, 1, 1)

		require.NoError(t, test.service.Save(test.session, &rule, "Created"))
		require.Len(t, test.stored(t), 1)
		require.Equal(t, []string{TaskRecountUser, "Rule-Cleanup"}, test.session.taskNames())
	})
}

// TestRule_Delete verifies what a delete removes, remembers, and queues
func TestRule_Delete(t *testing.T) {

	t.Run("a BLOCK rule is removed for good, and its relationships are queued for restore", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeActor, model.RuleActionBlock, svcaRuleActor)
		require.NoError(t, test.service.Save(test.session, &rule, "Created"))
		test.session.drainTasks()

		require.NoError(t, test.service.Delete(test.session, &rule, "Deleted"))

		require.Empty(t, test.stored(t), "no tombstone remains")
		require.Zero(t, test.ruleCount(t))

		tasks := test.session.drainTasks()
		require.Len(t, tasks, 2)
		require.Equal(t, TaskRecountUser, tasks[0].Name)
		require.Equal(t, "Rule-Cleanup", tasks[1].Name)
		require.Equal(t, false, tasks[1].Arguments["purgeAll"])
		require.Equal(t, false, tasks[1].Arguments["purgeNewsfeed"])
		require.Equal(t, true, tasks[1].Arguments["restore"])
		require.Equal(t, "ACTOR:"+svcaRuleActor, tasks[1].Arguments["matchKey"])

		// No suppression is written for a rule that was made here
		count, err := test.session.Collection("RuleSuppression").Count(exp.All())
		require.NoError(t, err)
		require.Zero(t, count)
	})

	t.Run("a MUTE rule queues only a recount", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.store(t, test.rule(model.RuleTypeActor, model.RuleActionMute, svcaRuleActor))

		require.NoError(t, test.service.Delete(test.session, &rule, "Deleted"))
		require.Empty(t, test.stored(t))
		require.Equal(t, []string{TaskRecountUser}, test.session.taskNames())
	})

	t.Run("an imported rule leaves a record that stops its re-import", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeActor, model.RuleActionMute, svcaRuleActor)
		rule.FollowingID = primitive.NewObjectID()
		rule.RemoteID = "https://lists.example/blocks/1"
		rule = test.store(t, rule)

		require.NoError(t, test.service.Delete(test.session, &rule, "Deleted"))
		require.Empty(t, test.stored(t))

		suppression := model.NewRuleSuppression()
		require.NoError(t, test.session.Collection("RuleSuppression").Load(exp.Equal("userId", test.userID), &suppression))
		require.Equal(t, "https://lists.example/blocks/1", suppression.RemoteID)
		require.Equal(t, rule.FollowingID, suppression.FollowingID)
	})

	t.Run("a rule that was never stored deletes without error", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeActor, model.RuleActionMute, svcaRuleActor)
		require.NoError(t, test.service.Delete(test.session, &rule, "Deleted"))
	})

	t.Run("a published rule that cannot be retracted is not deleted", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.rule(model.RuleTypeDomain, model.RuleActionBlock, "spam.example")
		rule.PublishDate = 1700000000
		rule = test.store(t, rule)

		err := test.service.Delete(test.session, &rule, "Deleted")
		require.Equal(t, "service.Rule.Delete", derp.Location(err))
		require.Equal(t, "Unpublishing Rule", derp.Message(err))
		require.Len(t, test.stored(t), 1)
	})

	// checkErr defines one failed method, and the message that Delete wraps it in
	checkErr := func(name string, fault string, wantMessage string, wantStored int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			test := newSvcaRuleTest(t)
			rule := test.rule(model.RuleTypeActor, model.RuleActionBlock, svcaRuleActor)
			rule.RemoteID = "https://lists.example/blocks/1"
			rule = test.store(t, rule)

			err := test.service.Delete(test.session.fail(fault), &rule, "Deleted")
			svcaRequireFault(t, err)
			require.Equal(t, "service.Rule.Delete", derp.Location(err))
			require.Equal(t, wantMessage, derp.Message(err))
			require.Empty(t, test.session.taskNames())

			test.session.heal()
			require.Len(t, test.stored(t), wantStored)
		})
	}

	checkErr("a failed suppression", "RuleSuppression.Load", "Suppressing re-import of deleted Rule", 1)
	checkErr("a failed delete", "Rule.HardDelete", "Deleting Rule", 1)

	t.Run("a failed rule count, outside a transaction", func(t *testing.T) {
		test := newSvcaRuleTest(t)
		rule := test.store(t, test.rule(model.RuleTypeActor, model.RuleActionBlock, svcaRuleActor))

		err := test.service.Delete(svcaPlainSession{test.session.fail("Rule.Count")}, &rule, "Deleted")
		svcaRequireFault(t, err)
		require.Equal(t, "service.Rule.Delete", derp.Location(err))
		require.Equal(t, "Calculating rule count", derp.Message(err))

		// The rule is already gone when the count fails
		test.session.heal()
		require.Empty(t, test.stored(t))
	})
}

// TestRule_DeleteByUserID verifies that one User's rules are deleted, and no one else's
func TestRule_DeleteByUserID(t *testing.T) {

	test := newSvcaRuleTest(t)

	test.store(t, test.rule(model.RuleTypeActor, model.RuleActionBlock, svcaRuleActor))
	test.store(t, test.rule(model.RuleTypeDomain, model.RuleActionMute, "spam.example"))

	other := test.rule(model.RuleTypeActor, model.RuleActionBlock, svcaRuleActor)
	other.UserID = primitive.NewObjectID()
	other = test.store(t, other)

	domain := test.rule(model.RuleTypeDomain, model.RuleActionBlock, "spam.example")
	domain.UserID = primitive.NilObjectID
	domain = test.store(t, domain)

	t.Run("a failed iterator is wrapped", func(t *testing.T) {
		test.session.fail("Rule.Iterator")
		defer test.session.heal()
		err := test.service.DeleteByUserID(test.session, test.userID, "Deleted with owner")
		svcaRequireFault(t, err)
		require.Equal(t, "service.Rule.DeleteByUserID", derp.Location(err))
	})

	t.Run("a failed delete stops the loop", func(t *testing.T) {
		test.session.fail("Rule.HardDelete")
		defer test.session.heal()
		err := test.service.DeleteByUserID(test.session, test.userID, "Deleted with owner")
		svcaRequireFault(t, err)
		require.Equal(t, "Deleting rule", derp.Message(err))
	})

	require.Len(t, test.stored(t), 4)
	require.NoError(t, test.service.DeleteByUserID(test.session, test.userID, "Deleted with owner"))

	remaining := test.stored(t)
	require.Len(t, remaining, 2)
	require.ElementsMatch(t, []primitive.ObjectID{other.RuleID, domain.RuleID}, []primitive.ObjectID{remaining[0].RuleID, remaining[1].RuleID})

	// Only the BLOCK rule queues a restore, and each rule queues a recount
	require.Equal(t, []string{TaskRecountUser, "Rule-Cleanup", TaskRecountUser}, test.session.taskNames())

	// A User with no rules is not an error
	require.NoError(t, test.service.DeleteByUserID(test.session, primitive.NewObjectID(), "Deleted with owner"))
}

// TestRule_Loaders verifies each lookup, and the arguments each one refuses
func TestRule_Loaders(t *testing.T) {

	test := newSvcaRuleTest(t)
	followingID := primitive.NewObjectID()

	mine := test.rule(model.RuleTypeActor, model.RuleActionBlock, svcaRuleActor)
	mine.FollowingID = followingID
	mine = test.store(t, mine)

	domain := test.rule(model.RuleTypeDomain, model.RuleActionBlock, "spam.example")
	domain.UserID = primitive.NilObjectID
	domain = test.store(t, domain)

	other := primitive.NewObjectID()

	// check defines one lookup that must find the expected rule
	check := func(name string, want primitive.ObjectID, load func(rule *model.Rule) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			rule := model.NewRule()
			require.NoError(t, load(&rule))
			require.Equal(t, want, rule.RuleID)
		})
	}

	// checkCode defines one lookup that must fail with the given status
	checkCode := func(name string, wantCode int, load func(rule *model.Rule) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			rule := model.NewRule()
			require.Equal(t, wantCode, derp.ErrorCode(load(&rule)))
		})
	}

	const invalid = http.StatusUnprocessableEntity
	const missing = http.StatusNotFound

	// LoadByID
	check("LoadByID finds the User's rule", mine.RuleID, func(rule *model.Rule) error {
		return test.service.LoadByID(test.session, test.userID, mine.RuleID, rule)
	})
	checkCode("LoadByID hides a domain rule", missing, func(rule *model.Rule) error {
		return test.service.LoadByID(test.session, other, domain.RuleID, rule)
	})
	checkCode("LoadByID hides another User's rule", missing, func(rule *model.Rule) error {
		return test.service.LoadByID(test.session, other, mine.RuleID, rule)
	})
	checkCode("LoadByID refuses a zero User", invalid, func(rule *model.Rule) error {
		return test.service.LoadByID(test.session, primitive.NilObjectID, mine.RuleID, rule)
	})
	checkCode("LoadByID refuses a zero rule", invalid, func(rule *model.Rule) error {
		return test.service.LoadByID(test.session, test.userID, primitive.NilObjectID, rule)
	})

	// LoadServerWideByID
	check("LoadServerWideByID finds a domain rule", domain.RuleID, func(rule *model.Rule) error {
		return test.service.LoadServerWideByID(test.session, domain.RuleID, rule)
	})
	checkCode("LoadServerWideByID hides a User's rule", missing, func(rule *model.Rule) error {
		return test.service.LoadServerWideByID(test.session, mine.RuleID, rule)
	})
	checkCode("LoadServerWideByID refuses a zero rule", invalid, func(rule *model.Rule) error {
		return test.service.LoadServerWideByID(test.session, primitive.NilObjectID, rule)
	})

	// LoadByToken
	check("LoadByToken finds the User's rule", mine.RuleID, func(rule *model.Rule) error {
		return test.service.LoadByToken(test.session, test.userID, mine.RuleID.Hex(), rule)
	})
	check("LoadByToken accepts upper-case hex", mine.RuleID, func(rule *model.Rule) error {
		return test.service.LoadByToken(test.session, test.userID, strings.ToUpper(mine.RuleID.Hex()), rule)
	})
	checkCode("LoadByToken hides a domain rule, unlike LoadByID", missing, func(rule *model.Rule) error {
		return test.service.LoadByToken(test.session, test.userID, domain.RuleID.Hex(), rule)
	})
	checkCode("LoadByToken refuses a zero User", invalid, func(rule *model.Rule) error {
		return test.service.LoadByToken(test.session, primitive.NilObjectID, mine.RuleID.Hex(), rule)
	})

	for _, token := range []string{"", "not-hex", mine.RuleID.Hex() + "0", mine.RuleID.Hex()[:23], "zzzzzzzzzzzzzzzzzzzzzzzz", " " + mine.RuleID.Hex()} {
		checkCode("LoadByToken refuses the token "+token, http.StatusInternalServerError, func(rule *model.Rule) error {
			return test.service.LoadByToken(test.session, test.userID, token, rule)
		})
	}

	// LoadByMatchKey
	check("LoadByMatchKey finds the User's rule by its canonical trigger", mine.RuleID, func(rule *model.Rule) error {
		return test.service.LoadByMatchKey(test.session, test.userID, model.RuleTypeActor, svcaRuleActor, rule)
	})
	check("LoadByMatchKey normalizes the host's letter case", mine.RuleID, func(rule *model.Rule) error {
		return test.service.LoadByMatchKey(test.session, test.userID, model.RuleTypeActor, "HTTPS://REMOTE.EXAMPLE/@bob", rule)
	})
	checkCode("LoadByMatchKey hides a domain rule", missing, func(rule *model.Rule) error {
		return test.service.LoadByMatchKey(test.session, other, model.RuleTypeDomain, "https://spam.example/anything", rule)
	})
	checkCode("LoadByMatchKey finds nothing for a handle, which is no key", missing, func(rule *model.Rule) error {
		return test.service.LoadByMatchKey(test.session, test.userID, model.RuleTypeActor, "@bob@remote.example", rule)
	})
	checkCode("LoadByMatchKey finds nothing for an unknown type", missing, func(rule *model.Rule) error {
		return test.service.LoadByMatchKey(test.session, test.userID, "PLANET", svcaRuleActor, rule)
	})
	checkCode("LoadByMatchKey finds nothing for a tag that normalizes to nothing", missing, func(rule *model.Rule) error {
		return test.service.LoadByMatchKey(test.session, test.userID, model.RuleTypeTag, "###", rule)
	})
	checkCode("LoadByMatchKey refuses a zero User", invalid, func(rule *model.Rule) error {
		return test.service.LoadByMatchKey(test.session, primitive.NilObjectID, model.RuleTypeActor, svcaRuleActor, rule)
	})
	checkCode("LoadByMatchKey refuses an empty type", invalid, func(rule *model.Rule) error {
		return test.service.LoadByMatchKey(test.session, test.userID, "", svcaRuleActor, rule)
	})
	checkCode("LoadByMatchKey refuses an empty trigger", invalid, func(rule *model.Rule) error {
		return test.service.LoadByMatchKey(test.session, test.userID, model.RuleTypeActor, "", rule)
	})

	// LoadByFollowing
	check("LoadByFollowing finds the rule its Following created", mine.RuleID, func(rule *model.Rule) error {
		return test.service.LoadByFollowing(test.session, test.userID, followingID, model.RuleTypeActor, svcaRuleActor, rule)
	})
	checkCode("LoadByFollowing matches the trigger as stored, not its key", missing, func(rule *model.Rule) error {
		return test.service.LoadByFollowing(test.session, test.userID, followingID, model.RuleTypeActor, "HTTPS://REMOTE.EXAMPLE/@bob", rule)
	})
	checkCode("LoadByFollowing hides a rule from another Following", missing, func(rule *model.Rule) error {
		return test.service.LoadByFollowing(test.session, test.userID, primitive.NewObjectID(), model.RuleTypeActor, svcaRuleActor, rule)
	})
	checkCode("LoadByFollowing refuses a zero User", invalid, func(rule *model.Rule) error {
		return test.service.LoadByFollowing(test.session, primitive.NilObjectID, followingID, model.RuleTypeActor, svcaRuleActor, rule)
	})
	checkCode("LoadByFollowing refuses a zero Following", invalid, func(rule *model.Rule) error {
		return test.service.LoadByFollowing(test.session, test.userID, primitive.NilObjectID, model.RuleTypeActor, svcaRuleActor, rule)
	})
	checkCode("LoadByFollowing refuses an empty type", invalid, func(rule *model.Rule) error {
		return test.service.LoadByFollowing(test.session, test.userID, followingID, "", svcaRuleActor, rule)
	})
	checkCode("LoadByFollowing refuses an empty trigger", invalid, func(rule *model.Rule) error {
		return test.service.LoadByFollowing(test.session, test.userID, followingID, model.RuleTypeActor, "", rule)
	})

	t.Run("a refused argument reads nothing from the database", func(t *testing.T) {
		session := svcaMemory(t).fail("Rule.Load")
		rule := model.NewRule()
		require.True(t, derp.IsValidation(test.service.LoadByID(session, primitive.NilObjectID, mine.RuleID, &rule)))
		require.True(t, derp.IsNotFound(test.service.LoadByMatchKey(session, test.userID, "PLANET", "x", &rule)))
	})
}

// TestRule_Queries verifies which rules each list returns, and in what order
func TestRule_Queries(t *testing.T) {

	test := newSvcaRuleTest(t)
	other := primitive.NewObjectID()

	// save stores one rule, with the given owner, type, action, trigger, and settings
	save := func(userID primitive.ObjectID, ruleType string, action string, trigger string, mutate func(rule *model.Rule)) model.Rule {
		rule := test.rule(ruleType, action, trigger)
		rule.UserID = userID

		if mutate != nil {
			mutate(&rule)
		}

		return test.store(t, rule)
	}

	public := func(publishDate int64) func(rule *model.Rule) {
		return func(rule *model.Rule) {
			rule.IsPublic = true
			rule.PublishDate = publishDate
		}
	}

	created := func(createDate int64) func(rule *model.Rule) {
		return func(rule *model.Rule) { rule.CreateDate = createDate }
	}

	save(test.userID, model.RuleTypeActor, model.RuleActionBlock, "https://b.example/@b", created(100))
	save(test.userID, model.RuleTypeActor, model.RuleActionBlock, "https://a.example/@a", created(200))
	save(test.userID, model.RuleTypeActor, model.RuleActionMute, "https://m.example/@m", created(300))
	save(test.userID, model.RuleTypeDomain, model.RuleActionBlock, "mine.example", public(10))
	save(test.userID, model.RuleTypeDomain, model.RuleActionMute, "newer.example", public(20))
	save(test.userID, model.RuleTypeDomain, model.RuleActionBlock, "private.example", nil)
	save(other, model.RuleTypeActor, model.RuleActionBlock, "https://other.example/@o", nil)
	save(other, model.RuleTypeDomain, model.RuleActionBlock, "other.example", public(30))
	save(primitive.NilObjectID, model.RuleTypeDomain, model.RuleActionBlock, "z-domain.example", public(5))
	save(primitive.NilObjectID, model.RuleTypeDomain, model.RuleActionBlock, "a-domain.example", nil)
	save(primitive.NilObjectID, model.RuleTypeDomain, model.RuleActionMute, "muted-domain.example", nil)
	save(primitive.NilObjectID, model.RuleTypeActor, model.RuleActionBlock, "https://admin.example/@x", nil)
	deleted := save(test.userID, model.RuleTypeActor, model.RuleActionBlock, "https://deleted.example/@d", func(rule *model.Rule) { rule.DeleteDate = 1 })

	// check defines one list, and the triggers it must return in order
	check := func(name string, want []string, query func() ([]model.Rule, error)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			rules, err := query()
			require.NoError(t, err)
			require.Equal(t, want, svcaRuleTriggers(rules))
		})
	}

	check("QueryDomainBlocks returns the domain's own blocks, by trigger",
		[]string{"a-domain.example", "z-domain.example"},
		func() ([]model.Rule, error) { return test.service.QueryDomainBlocks(test.session) })

	check("QueryBlockedActors returns the User's and the domain's actor blocks, by trigger",
		[]string{"https://a.example/@a", "https://admin.example/@x", "https://b.example/@b"},
		func() ([]model.Rule, error) { return test.service.QueryBlockedActors(test.session, test.userID) })

	check("QueryActorRulesByAction returns only the User's own blocks, newest first",
		[]string{"https://a.example/@a", "https://b.example/@b"},
		func() ([]model.Rule, error) {
			return test.service.QueryActorRulesByAction(test.session, test.userID, model.RuleActionBlock, exp.All())
		})

	check("QueryActorRulesByAction honors extra criteria and options",
		[]string{"https://m.example/@m"},
		func() ([]model.Rule, error) {
			return test.service.QueryActorRulesByAction(test.session, test.userID, model.RuleActionMute, exp.GreaterThan("createDate", 0), option.MaxRows(1))
		})

	check("QueryActorRulesByAction returns nothing for an unknown action", []string{},
		func() ([]model.Rule, error) {
			return test.service.QueryActorRulesByAction(test.session, test.userID, "NUKE", exp.All())
		})

	check("QueryByTypeDomain returns the public domain rules a User sees, newest publication first",
		[]string{"newer.example", "mine.example", "z-domain.example"},
		func() ([]model.Rule, error) {
			return test.service.QueryByTypeDomain(test.session, test.userID, exp.All())
		})

	check("QueryByType honors extra criteria",
		[]string{"mine.example", "z-domain.example"},
		func() ([]model.Rule, error) {
			return test.service.QueryByType(test.session, test.userID, model.RuleTypeDomain, exp.Equal("action", model.RuleActionBlock))
		})

	check("QueryByType returns nothing for a type with no public rules", []string{},
		func() ([]model.Rule, error) {
			return test.service.QueryByType(test.session, test.userID, model.RuleTypeActor, exp.All())
		})

	t.Run("Count, Query, List and Range leave out a deleted rule", func(t *testing.T) {
		criteria := exp.Equal("userId", test.userID).AndEqual("type", model.RuleTypeActor)

		count, err := test.service.Count(test.session, criteria)
		require.NoError(t, err)
		require.Equal(t, int64(3), count)

		queried, err := test.service.Query(test.session, criteria, option.SortAsc("trigger"))
		require.NoError(t, err)
		require.Equal(t, []string{"https://a.example/@a", "https://b.example/@b", "https://m.example/@m"}, svcaRuleTriggers(queried))

		iterator, err := test.service.List(test.session, criteria)
		require.NoError(t, err)
		require.Equal(t, 3, iterator.Count())
		require.NoError(t, iterator.Close())

		ranged, err := test.service.RangeByUserID(test.session, test.userID)
		require.NoError(t, err)
		require.Len(t, slices.Collect(ranged), 6, "a User's range leaves out the domain's rules")
	})

	t.Run("QueryIDOnly returns only IDs", func(t *testing.T) {
		ids, err := test.service.QueryIDOnly(test.session, exp.Equal("userId", other))
		require.NoError(t, err)
		require.Len(t, ids, 2)
		require.False(t, ids[0].ID.IsZero())
	})

	t.Run("QueryByMatchKeys returns summaries of the User's and the domain's matching rules", func(t *testing.T) {
		summaries, err := test.service.QueryByMatchKeys(test.session, test.userID, []string{"ACTOR:https://a.example/@a", "DOMAIN:a-domain.example", "ACTOR:https://other.example/@o"})
		require.NoError(t, err)

		keys := make([]string, 0)
		for _, summary := range summaries {
			keys = append(keys, summary.MatchKey)
		}

		require.ElementsMatch(t, []string{"ACTOR:https://a.example/@a", "DOMAIN:a-domain.example"}, keys)

		// No keys means no query
		none, err := test.service.QueryByMatchKeys(svcaMemory(t).fail("Rule.Query"), test.userID, nil)
		require.NoError(t, err)
		require.Empty(t, none)
		require.NotNil(t, none)
	})

	t.Run("HardDeleteByID removes one rule of one User, with no side effects", func(t *testing.T) {

		// Another User's ID removes nothing
		require.NoError(t, test.service.HardDeleteByID(test.session, other, deleted.RuleID))
		count, err := test.session.Collection("Rule").Count(exp.Equal("_id", deleted.RuleID))
		require.NoError(t, err)
		require.Equal(t, int64(1), count)

		// The owner's ID removes it, deleted or not
		require.NoError(t, test.service.HardDeleteByID(test.session, test.userID, deleted.RuleID))
		count, err = test.session.Collection("Rule").Count(exp.Equal("_id", deleted.RuleID))
		require.NoError(t, err)
		require.Zero(t, count)
		require.Empty(t, test.session.taskNames())

		// Zero IDs remove nothing, and are not an error
		require.NoError(t, test.service.HardDeleteByID(test.session, primitive.NilObjectID, primitive.NilObjectID))
	})

	t.Run("IsActorBlocked is TRUE for a BLOCK rule, and FALSE for a MUTE rule", func(t *testing.T) {
		blocked, err := test.service.IsActorBlocked(test.session, test.userID, svcaDocument(mapof.Any{vocab.PropertyActor: "https://a.example/@a"}))
		require.NoError(t, err)
		require.True(t, blocked)

		blocked, err = test.service.IsActorBlocked(test.session, test.userID, svcaDocument(mapof.Any{vocab.PropertyActor: "https://m.example/@m"}))
		require.NoError(t, err)
		require.False(t, blocked)

		// A domain block reaches every actor on that host
		blocked, err = test.service.IsActorBlocked(test.session, other, svcaDocument(mapof.Any{vocab.PropertyActor: "https://a-domain.example/@anyone"}))
		require.NoError(t, err)
		require.True(t, blocked)

		// A document with no actor matches nothing
		blocked, err = test.service.IsActorBlocked(test.session, test.userID, streams.NilDocument())
		require.NoError(t, err)
		require.False(t, blocked)
	})

	t.Run("an expired BLOCK rule no longer blocks", func(t *testing.T) {
		save(test.userID, model.RuleTypeActor, model.RuleActionBlock, "https://expired.example/@e", func(rule *model.Rule) {
			rule.ExpireDate = time.Now().Add(-time.Hour).Unix()
		})

		blocked, err := test.service.IsActorBlocked(test.session, test.userID, svcaDocument(mapof.Any{vocab.PropertyActor: "https://expired.example/@e"}))
		require.NoError(t, err)
		require.False(t, blocked)
		require.False(t, test.service.DeliveryBlocked(test.session, test.userID, "https://expired.example/@e"))
	})
}

// TestRule_ModelService verifies the generic methods that every model service has
func TestRule_ModelService(t *testing.T) {

	test := newSvcaRuleTest(t)

	require.Equal(t, "Rule", test.service.ObjectType())

	// ObjectNew returns a private MUTE rule against an actor, with an ID of its own
	created, ok := test.service.ObjectNew().(*model.Rule)
	require.True(t, ok)
	require.False(t, created.RuleID.IsZero())
	require.Equal(t, model.RuleTypeActor, created.Type)
	require.Equal(t, model.RuleActionMute, created.Action)
	require.Equal(t, created.RuleID, test.service.ObjectID(created))

	// Any other object has no ID, and is neither saved nor deleted
	wrongType := model.NewUser()
	require.Equal(t, primitive.NilObjectID, test.service.ObjectID(&wrongType))
	require.Equal(t, primitive.NilObjectID, test.service.ObjectID(nil))

	err := test.service.ObjectSave(test.session, &wrongType, "test")
	require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	require.Equal(t, "service.Rule.ObjectSave", derp.Location(err))

	err = test.service.ObjectDelete(test.session, &wrongType, "test")
	require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	require.Equal(t, "service.Rule.ObjectDelete", derp.Location(err))

	// No one may act on a rule through the generic path
	require.True(t, derp.IsUnauthorized(test.service.ObjectUserCan(created, model.Authorization{DomainOwner: true}, "view")))

	// The schema declares no following ID and no match key, so no form can write either
	_, found := test.service.Schema().GetElement("followingId")
	require.False(t, found)
	_, found = test.service.Schema().GetElement("matchKey")
	require.False(t, found)
	_, found = test.service.Schema().GetElement("trigger")
	require.True(t, found)

	// Save, load, query and delete through the generic path
	created.UserID = test.userID
	created.Trigger = svcaRuleActor
	require.NoError(t, test.service.ObjectSave(test.session, created, "test"))

	loaded, err := test.service.ObjectLoad(test.session, exp.Equal("_id", created.RuleID))
	require.NoError(t, err)
	require.Equal(t, "ACTOR:"+svcaRuleActor, loaded.(*model.Rule).MatchKey)

	queried := make([]model.Rule, 0)
	require.NoError(t, test.service.ObjectQuery(test.session, &queried, exp.Equal("userId", test.userID)))
	require.Len(t, queried, 1)

	require.NoError(t, test.service.ObjectDelete(test.session, created, "test"))

	missing, err := test.service.ObjectLoad(test.session, exp.Equal("_id", created.RuleID))
	require.True(t, derp.IsNotFound(err))
	require.NotNil(t, missing, "a failed load still returns a new rule")
}

// TestRule_DatabaseErrors verifies that each plain read and delete returns or wraps a failed call
func TestRule_DatabaseErrors(t *testing.T) {

	service := &Rule{}
	userID := primitive.NewObjectID()
	ruleID := primitive.NewObjectID()

	// checkErr defines one call that must report the failed method, from the named location
	checkErr := func(name string, fault string, wantLocation string, call func(session data.Session) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			err := call(svcaMemory(t).fail(fault))
			svcaRequireFault(t, err)
			require.Equal(t, wantLocation, derp.Location(err))
		})
	}

	checkErr("Count", "Rule.Count", "service.svcaSession", func(session data.Session) error {
		_, err := service.Count(session, exp.All())
		return err
	})

	checkErr("Query", "Rule.Query", "service.svcaSession", func(session data.Session) error {
		result, err := service.Query(session, exp.All())
		require.Empty(t, result)
		return err
	})

	checkErr("QuerySummary", "Rule.Query", "service.svcaSession", func(session data.Session) error {
		_, err := service.QuerySummary(session, exp.All())
		return err
	})

	checkErr("QueryIDOnly", "Rule.Query", "service.svcaSession", func(session data.Session) error {
		_, err := service.QueryIDOnly(session, exp.All())
		return err
	})

	checkErr("ObjectQuery", "Rule.Query", "service.svcaSession", func(session data.Session) error {
		result := make([]model.Rule, 0)
		return service.ObjectQuery(session, &result, exp.All())
	})

	checkErr("Range", "Rule.Iterator", "service.Rule.Range", func(session data.Session) error {
		result, err := service.RangeByUserID(session, userID)
		require.Nil(t, result)
		return err
	})

	checkErr("Load", "Rule.Load", "service.Rule.Load", func(session data.Session) error {
		rule := model.NewRule()
		return service.LoadByID(session, userID, ruleID, &rule)
	})

	checkErr("HardDeleteByID", "Rule.HardDelete", "service.Rule.HardDeleteByID", func(session data.Session) error {
		return service.HardDeleteByID(session, userID, ruleID)
	})

	checkErr("DispositionForKeys", "Rule.Query", "service.Rule.DispositionForKeys", func(session data.Session) error {
		disposition, err := service.DispositionForKeys(session, userID, []string{"ACTOR:x"}, 0)
		require.Equal(t, model.RuleDisposition{}, disposition)
		return err
	})

	checkErr("IsActorBlocked", "Rule.Query", "service.Rule.IsActorBlocked", func(session data.Session) error {
		blocked, err := service.IsActorBlocked(session, userID, svcaDocument(mapof.Any{vocab.PropertyActor: svcaRuleActor}))
		require.False(t, blocked)
		return err
	})

	t.Run("DeliveryBlocked reads a failed query as blocked", func(t *testing.T) {
		require.True(t, service.DeliveryBlocked(svcaMemory(t).fail("Rule.Query"), userID, svcaRuleActor))
		require.True(t, service.DeliveryBlocked(svcaMemory(t).fail("Rule.Query"), userID, ""))
	})
}

// TestRule_ResolveActorAddress verifies the canonical address, and the refusal, of an actor lookup
func TestRule_ResolveActorAddress(t *testing.T) {

	service := &Rule{activityStreamService: svcaActorLoader{
		"@bob@remote.example":   svcaRuleActor,
		"@blank@remote.example": "",
	}}

	resolved, err := service.resolveActorAddress("@bob@remote.example")
	require.NoError(t, err)
	require.Equal(t, svcaRuleActor, resolved)

	// An address that does not resolve is a validation error that names the address
	resolved, err = service.resolveActorAddress("@nobody@remote.example")
	require.True(t, derp.IsValidation(err))
	require.Equal(t, "Address not found", derp.Message(err))
	require.Empty(t, resolved)
	require.Contains(t, derp.Details(err), any("@nobody@remote.example"))

	// This looks wrong: an actor document with no id resolves to an empty address, with no error
	resolved, err = service.resolveActorAddress("@blank@remote.example")
	require.NoError(t, err)
	require.Empty(t, resolved)
}

// TestRule_ByUserID verifies that the owner criteria matches the User and the domain, and no one else
func TestRule_ByUserID(t *testing.T) {

	service := &Rule{}
	userID := primitive.NewObjectID()

	// match reports whether a rule owned by ownerID satisfies the criteria for userID
	match := func(userID primitive.ObjectID, ownerID primitive.ObjectID) bool {
		return service.byUserID(userID).Match(func(predicate exp.Predicate) bool {
			require.Equal(t, "userId", predicate.Field)
			require.Equal(t, exp.OperatorIn, predicate.Operator)
			return slices.Contains(predicate.Value.([]primitive.ObjectID), ownerID)
		})
	}

	require.True(t, match(userID, userID))
	require.True(t, match(userID, primitive.NilObjectID))
	require.False(t, match(userID, primitive.NewObjectID()))
	require.True(t, match(primitive.NilObjectID, primitive.NilObjectID))
	require.False(t, match(primitive.NilObjectID, userID))
}

// FuzzRule_LoadByToken verifies that a token is either a 24-digit hex ID or an error, and never a panic
func FuzzRule_LoadByToken(f *testing.F) {

	for _, seed := range []string{"", "not-hex", "5f9b3b3b3b3b3b3b3b3b3b3b", "5F9B3B3B3B3B3B3B3B3B3B3B", "5f9b3b3b3b3b3b3b3b3b3b3", "zzzzzzzzzzzzzzzzzzzzzzzz", "\xff", "000000000000000000000000"} {
		f.Add(seed)
	}

	session, err := mockdb.New().Session(context.Background())

	if err != nil {
		f.Fatal(err)
	}

	f.Fuzz(func(t *testing.T, token string) {

		service := &Rule{}
		rule := model.NewRule()
		err := service.LoadByToken(session, primitive.NewObjectID(), token, &rule)

		// The in-memory database has no rules, so every token fails one way or the other
		require.Error(t, err)

		if _, parseErr := primitive.ObjectIDFromHex(token); parseErr != nil {
			require.Equal(t, "service.Rule.LoadByToken", derp.Location(err))
			return
		}

		require.True(t, derp.IsNotFound(err))
	})
}

// FuzzRule_LoadByMatchKey verifies that any type and trigger are refused or looked up, and never panic
func FuzzRule_LoadByMatchKey(f *testing.F) {

	f.Add("ACTOR", "https://remote.example/@bob")
	f.Add("DOMAIN", "spam.example")
	f.Add("TAG", "#Spoilers")
	f.Add("TAG", "###")
	f.Add("", "")
	f.Add("PLANET", "\xff")
	f.Add("ACTOR", "@bob@remote.example")

	session, err := mockdb.New().Session(context.Background())

	if err != nil {
		f.Fatal(err)
	}

	f.Fuzz(func(t *testing.T, ruleType string, trigger string) {

		service := &Rule{}
		rule := model.NewRule()
		err := service.LoadByMatchKey(session, primitive.NewObjectID(), ruleType, trigger, &rule)

		// An empty argument is refused, and everything else is not found in an empty database
		if (ruleType == "") || (trigger == "") {
			require.True(t, derp.IsValidation(err))
			return
		}

		require.True(t, derp.IsNotFound(err))
	})
}
