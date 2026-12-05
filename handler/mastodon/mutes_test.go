package mastodon

import (
	"strconv"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// m1ActorRule saves an ACTOR Rule for a User straight to the database, so nothing is resolved or sent
func m1ActorRule(t *testing.T, site *m1Site, userID primitive.ObjectID, action string, actorURL string) model.Rule {

	t.Helper()

	rule := model.NewRule()
	rule.UserID = userID
	rule.Type = model.RuleTypeActor
	rule.Action = action
	rule.Trigger = actorURL
	rule.MatchKey = model.RuleMatchKey(model.RuleTypeActor, actorURL)

	m1Save(t, site.session(t), "Rule", &rule)
	return rule
}

// TestGetMutes lists the accounts a User has muted, and only those
func TestGetMutes(t *testing.T) {

	site := m1NewSite(t)
	remote := m1NewRemote(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")
	carol := site.user(t, "carol")
	daveURL := remote.actor("dave")

	t.Run("a User who has muted nobody gets an empty list", func(t *testing.T) {
		accounts, pageInfo, err := GetMutes(site.server)(m1Auth(alice), txn.GetMutes{Host: site.host})
		require.NoError(t, err)
		require.Empty(t, accounts)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	// Three mutes and one block for alice, and one mute for bob
	first := m1ActorRule(t, site, alice.UserID, model.RuleActionMute, bob.ProfileURL)
	second := m1ActorRule(t, site, alice.UserID, model.RuleActionMute, daveURL)
	third := m1ActorRule(t, site, alice.UserID, model.RuleActionMute, m1DeadURL)
	m1ActorRule(t, site, alice.UserID, model.RuleActionBlock, carol.ProfileURL)
	m1ActorRule(t, site, bob.UserID, model.RuleActionMute, carol.ProfileURL)

	// Give the three mutes distinct, known dates, oldest first
	session := site.session(t)

	for index, rule := range []*model.Rule{&first, &second, &third} {
		rule.CreateDate = int64(1000 + index)
		m1Save(t, session, "Rule", rule)
	}

	t.Run("mutes are listed newest first: a local User, a remote actor, and one that cannot be reached", func(t *testing.T) {
		accounts, pageInfo, err := GetMutes(site.server)(m1Auth(alice), txn.GetMutes{Host: site.host})
		require.NoError(t, err)
		require.Len(t, accounts, 3)

		require.Equal(t, "ghost", accounts[0].Username, "an unreachable actor is still listed, from its address alone")
		require.Equal(t, model.EncodeRemoteAccountID(m1DeadURL), accounts[0].ID)
		require.Equal(t, "dave", accounts[1].Username)

		// The caller's own mute stops their client reading the actor, so only the address is shown.
		// This looks wrong: a reachable muted account is listed without its name or picture.
		require.Empty(t, accounts[1].DisplayName)
		require.Equal(t, model.EncodeRemoteAccountID(daveURL), accounts[1].ID)
		require.Equal(t, bob.UserID.Hex(), accounts[2].ID)

		require.Equal(t, toot.PageInfo{MaxID: "1000", MinID: "1002"}, pageInfo)
	})

	t.Run("the limit and the cursors page the list", func(t *testing.T) {
		accounts, pageInfo, err := GetMutes(site.server)(m1Auth(alice), txn.GetMutes{Host: site.host, Limit: 1})
		require.NoError(t, err)
		require.Len(t, accounts, 1)
		require.Equal(t, toot.PageInfo{MaxID: "1002", MinID: "1002"}, pageInfo)

		accounts, pageInfo, err = GetMutes(site.server)(m1Auth(alice), txn.GetMutes{Host: site.host, MaxID: "1002", Limit: 400})
		require.NoError(t, err)
		require.Len(t, accounts, 2)
		require.Equal(t, toot.PageInfo{MaxID: "1000", MinID: "1001"}, pageInfo)

		accounts, _, err = GetMutes(site.server)(m1Auth(alice), txn.GetMutes{Host: site.host, MinID: "1001"})
		require.NoError(t, err)
		require.Len(t, accounts, 1)

		accounts, pageInfo, err = GetMutes(site.server)(m1Auth(alice), txn.GetMutes{Host: site.host, SinceID: strconv.Itoa(5000)})
		require.NoError(t, err)
		require.Empty(t, accounts)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("another User's mutes are their own", func(t *testing.T) {
		accounts, _, err := GetMutes(site.server)(m1Auth(bob), txn.GetMutes{Host: site.host})
		require.NoError(t, err)
		require.Len(t, accounts, 1)
		require.Equal(t, carol.UserID.Hex(), accounts[0].ID)
	})

	t.Run("an anonymous caller has no mutes", func(t *testing.T) {
		accounts, _, err := GetMutes(site.server)(model.Authorization{}, txn.GetMutes{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, []object.Account{}, accounts)
	})

	t.Run("an unknown host is refused", func(t *testing.T) {
		accounts, _, err := GetMutes(site.server)(m1Auth(alice), txn.GetMutes{Host: "unknown.example"})
		m1RequireFailure(t, err, "Unrecognized Domain")
		require.Equal(t, "handler.mastodon.GetMutes", derp.Location(err))
		require.Nil(t, accounts)
	})

	t.Run("a closed database fails the query", func(t *testing.T) {
		closed := m1ClosedSite(t)
		_, _, err := GetMutes(closed.server)(m1Auth(alice), txn.GetMutes{Host: closed.host})
		m1RequireFailure(t, err, "Querying rules")
	})
}
