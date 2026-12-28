package mastodon

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
)

// m0AccountURLs returns the profile URL of each account, in order
func m0AccountURLs(accounts []object.Account) []string {

	urls := make([]string, len(accounts))

	for index, account := range accounts {
		urls[index] = account.URL
	}

	return urls
}

// TestGetBlocks runs the blocks list, and the conversions under it, against one site
func TestGetBlocks(t *testing.T) {

	site := m0NewSite(t)
	broken := m0BrokenSite(t)
	handler := GetBlocks(site.server)

	bob, _ := site.user(t, "bob")

	// A remote actor that is already in the cache, so loading it reaches nothing
	const cached = "https://other.test/users/cached"
	site.cache(t, map[string]any{
		"id":                cached,
		"type":              "Person",
		"preferredUsername": "cached",
		"name":              "Cached Actor",
		"url":               "https://other.test/@cached",
		"summary":           "<p>From the cache</p>",
		"published":         "2020-01-02T03:04:05Z",
		"icon":              map[string]any{"type": "Image", "url": "https://other.test/icon.png"},
	})

	// A cached document that is not an actor
	const note = "https://other.test/notes/1"
	site.cache(t, map[string]any{"id": note, "type": "Note", "content": "not an actor"})

	t.Run("a host this server does not serve", func(t *testing.T) {
		_, alice := site.user(t, "hostalice")
		accounts, pageInfo, err := handler(alice, txn.GetBlocks{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)
		require.Nil(t, accounts)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("a failing database", func(t *testing.T) {
		_, alice := site.user(t, "brokenalice")
		accounts, pageInfo, err := GetBlocks(broken.server)(alice, txn.GetBlocks{Host: broken.host})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Querying rules", derp.Message(err))
		require.Nil(t, accounts)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("nobody blocked", func(t *testing.T) {
		_, alice := site.user(t, "emptyalice")
		accounts, pageInfo, err := handler(alice, txn.GetBlocks{Host: site.host})
		require.NoError(t, err)
		require.NotNil(t, accounts, "an empty array, never null")
		require.Empty(t, accounts)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("an anonymous caller has no blocks", func(t *testing.T) {
		accounts, _, err := handler(model.Authorization{}, txn.GetBlocks{Host: site.host})
		require.NoError(t, err)
		require.Empty(t, accounts)
	})

	t.Run("each kind of blocked actor, newest first", func(t *testing.T) {

		_, alice := site.user(t, "kindsalice")
		_, other := site.user(t, "kindsother")

		// Three blocks of Alice's own, oldest first
		local := site.rule(t, alice.UserID, model.RuleTypeActor, model.RuleActionBlock, bob.ProfileURL)
		site.rule(t, alice.UserID, model.RuleTypeActor, model.RuleActionBlock, cached)
		plain := site.rule(t, alice.UserID, model.RuleTypeActor, model.RuleActionBlock, "not a url")

		// Rules that are not Alice's own blocks of an actor
		site.rule(t, alice.UserID, model.RuleTypeActor, model.RuleActionMute, "https://other.test/users/muted")
		site.rule(t, alice.UserID, model.RuleTypeDomain, model.RuleActionBlock, "blocked.test")
		site.rule(t, alice.UserID, model.RuleTypeTag, model.RuleActionBlock, "blockedtag")
		site.rule(t, other.UserID, model.RuleTypeActor, model.RuleActionBlock, "https://other.test/users/theirs")

		accounts, pageInfo, err := handler(alice, txn.GetBlocks{Host: site.host})
		require.NoError(t, err)
		require.Len(t, accounts, 3)

		// An address that cannot be loaded is listed by the address alone, dated by its rule
		require.Equal(t, "not a url", accounts[0].URL)
		require.Equal(t, model.EncodeRemoteAccountID("not a url"), accounts[0].ID)
		require.Equal(t, "", accounts[0].Username)
		require.Equal(t, model.MastodonDate(time.UnixMilli(plain.CreateDate)), accounts[0].CreatedAt)

		// This looks wrong: the caller's own block stops their client loading the actor, even from the
		// cache, so a blocked remote actor is always listed by its address alone
		require.Equal(t, model.EncodeRemoteAccountID(cached), accounts[1].ID)
		require.Equal(t, cached, accounts[1].URL)
		require.Equal(t, "cached", accounts[1].Username)
		require.Equal(t, "cached@other.test", accounts[1].Acct)
		require.Equal(t, "", accounts[1].DisplayName)
		require.Equal(t, "", accounts[1].Note)

		// A User on this server is described by their own record
		require.Equal(t, bob.UserID.Hex(), accounts[2].ID)
		require.Equal(t, "bob", accounts[2].Username)
		require.Equal(t, "bob", accounts[2].Acct)
		require.Equal(t, bob.ProfileURL, accounts[2].URL)

		// The cursors are the create dates of the oldest and newest rules on the page
		require.Equal(t, toot.PageInfo{
			MaxID: strconv.FormatInt(local.CreateDate, 10),
			MinID: strconv.FormatInt(plain.CreateDate, 10),
		}, pageInfo)

		// The other User sees only their own block
		theirs, _, err := handler(other, txn.GetBlocks{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, []string{"https://other.test/users/theirs"}, m0AccountURLs(theirs))
	})

	t.Run("limits and cursors", func(t *testing.T) {

		_, alice := site.user(t, "pagealice")

		// Forty-five blocks, oldest first, of addresses that load nothing
		rules := make([]model.Rule, 45)
		for index := range rules {
			rules[index] = site.rule(t, alice.UserID, model.RuleTypeActor, model.RuleActionBlock, "blocked "+strconv.Itoa(index))
		}

		// check asks for one page and confirms which blocks come back, by their index
		check := func(name string, transaction txn.GetBlocks, first int, last int) {
			t.Helper()
			t.Run(name, func(t *testing.T) {
				transaction.Host = site.host
				accounts, pageInfo, err := handler(alice, transaction)
				require.NoError(t, err)

				want := make([]string, 0, first-last+1)
				for index := first; index >= last; index-- {
					want = append(want, "blocked "+strconv.Itoa(index))
				}

				require.Equal(t, want, m0AccountURLs(accounts))
				require.Equal(t, strconv.FormatInt(rules[first].CreateDate, 10), pageInfo.MinID)
				require.Equal(t, strconv.FormatInt(rules[last].CreateDate, 10), pageInfo.MaxID)
			})
		}

		check("no limit means twenty", txn.GetBlocks{}, 44, 25)
		check("a negative limit means twenty", txn.GetBlocks{Limit: -1}, 44, 25)
		check("a limit of one", txn.GetBlocks{Limit: 1}, 44, 44)
		check("a limit of forty", txn.GetBlocks{Limit: 40}, 44, 5)
		check("a limit over forty is forty", txn.GetBlocks{Limit: 1000}, 44, 5)
		check("older than a cursor", txn.GetBlocks{MaxID: strconv.FormatInt(rules[25].CreateDate, 10)}, 24, 5)
		check("newer than a cursor is still the newest page", txn.GetBlocks{MinID: strconv.FormatInt(rules[40].CreateDate, 10)}, 44, 41)
		check("since a cursor", txn.GetBlocks{SinceID: strconv.FormatInt(rules[42].CreateDate, 10)}, 44, 43)
		check("between two cursors", txn.GetBlocks{MinID: strconv.FormatInt(rules[10].CreateDate, 10), MaxID: strconv.FormatInt(rules[14].CreateDate, 10)}, 13, 11)
		check("a cursor that is not a number is ignored", txn.GetBlocks{MaxID: "garbage", MinID: rules[3].RuleID.Hex(), SinceID: "1e3"}, 44, 25)

		t.Run("a cursor past either end gives an empty page", func(t *testing.T) {
			accounts, pageInfo, err := handler(alice, txn.GetBlocks{Host: site.host, MaxID: "0"})
			require.NoError(t, err)
			require.Empty(t, accounts)
			require.Equal(t, toot.PageInfo{}, pageInfo)

			accounts, _, err = handler(alice, txn.GetBlocks{Host: site.host, MinID: "9223372036854775807"})
			require.NoError(t, err)
			require.Empty(t, accounts)
		})
	})

	t.Run("actorToAccount", func(t *testing.T) {

		_, alice := site.user(t, "actoralice")
		session := site.session(t)
		since := time.Date(2021, 2, 3, 4, 5, 6, 0, time.UTC)

		t.Run("a User on this server, matched without regard to case", func(t *testing.T) {
			account := actorToAccount(site.factory, session, alice, actorRef{url: bob.ProfileURL, since: since}, false)
			require.Equal(t, bob.UserID.Hex(), account.ID)
		})

		t.Run("a cached actor that the caller has not blocked is described by its own document", func(t *testing.T) {
			account := actorToAccount(site.factory, session, alice, actorRef{url: cached, since: since}, false)
			require.Equal(t, model.EncodeRemoteAccountID(cached), account.ID)
			require.Equal(t, "cached", account.Username)
			require.Equal(t, "cached@other.test", account.Acct)
			require.Equal(t, "Cached Actor", account.DisplayName)
			require.Equal(t, "https://other.test/@cached", account.URL)
			require.Equal(t, "From the cache", account.Note, "the summary loses its markup")
			require.Equal(t, "https://other.test/icon.png", account.Avatar)
			require.Equal(t, "2020-01-02T03:04:05.000Z", account.CreatedAt)
		})

		t.Run("a cached document that is not an actor is listed by its address", func(t *testing.T) {
			account := actorToAccount(site.factory, session, alice, actorRef{url: note, since: since}, false)
			require.Equal(t, model.EncodeRemoteAccountID(note), account.ID)
			require.Equal(t, "1", account.Username, "the name is the last part of the address")
			require.Equal(t, "1@other.test", account.Acct)
			require.Equal(t, "2021-02-03T04:05:06.000Z", account.CreatedAt)
			require.Equal(t, site.factory.Host()+"/.themes/global/resources/emissary/default-avatar.png?v=2", account.Avatar)
		})

		t.Run("an empty address", func(t *testing.T) {
			account := actorToAccount(site.factory, session, alice, actorRef{}, false)
			require.Equal(t, model.EncodeRemoteAccountID(""), account.ID)
			require.Equal(t, "", account.URL)
			require.NotEmpty(t, account.CreatedAt, "a missing date becomes the time of the request")
		})
	})

	t.Run("actorsToAccounts keeps the order it was given, and an empty list stays empty", func(t *testing.T) {

		_, alice := site.user(t, "orderalice")
		session := site.session(t)

		empty := actorsToAccounts(site.factory, session, alice, nil, false)
		require.NotNil(t, empty)
		require.Empty(t, empty)

		// More actors than run at once
		actors := make([]actorRef, 40)
		want := make([]string, 40)
		for index := range actors {
			want[index] = "actor " + strconv.Itoa(index)
			actors[index] = actorRef{url: want[index]}
		}

		require.Equal(t, want, m0AccountURLs(actorsToAccounts(site.factory, session, alice, actors, false)))
	})

	t.Run("ruleActorsToAccounts dates each account by its rule", func(t *testing.T) {

		_, alice := site.user(t, "rulealice")

		rule := model.NewRule()
		rule.Trigger = "nobody"
		rule.CreateDate = time.Date(2022, 3, 4, 5, 6, 7, 0, time.UTC).UnixMilli()

		accounts := ruleActorsToAccounts(site.factory, site.session(t), alice, []model.Rule{rule})
		require.Len(t, accounts, 1)
		require.Equal(t, "nobody", accounts[0].URL)
		require.Equal(t, "2022-03-04T05:06:07.000Z", accounts[0].CreatedAt)

		require.Empty(t, ruleActorsToAccounts(site.factory, site.session(t), alice, nil))
	})
}
