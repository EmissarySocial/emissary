package mastodon

import (
	"math"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestReactorLimit confirms a client's page size is clamped to Mastodon's documented range
func TestReactorLimit(t *testing.T) {

	require.Equal(t, reactorDefaultLimit, reactorLimit(0))
	require.Equal(t, reactorDefaultLimit, reactorLimit(-1))
	require.Equal(t, 10, reactorLimit(10))
	require.Equal(t, reactorMaxLimit, reactorLimit(80))
	require.Equal(t, reactorMaxLimit, reactorLimit(500))
}

// TestRemoteListName confirms a boost reads the "reblogged_by" list and everything else "favourited_by"
func TestRemoteListName(t *testing.T) {

	require.Equal(t, "reblogged_by", remoteListName(vocab.ActivityTypeAnnounce))
	require.Equal(t, "favourited_by", remoteListName(vocab.ActivityTypeLike))
	require.Equal(t, "favourited_by", remoteListName(vocab.ActivityTypeDislike))
	require.Equal(t, "favourited_by", remoteListName(""))
	require.Equal(t, "favourited_by", remoteListName("announce"), "the type is matched exactly")
}

// TestReactorLimit_Extremes confirms the clamp holds at the ends of the integer range
func TestReactorLimit_Extremes(t *testing.T) {

	require.Equal(t, 1, reactorLimit(1))
	require.Equal(t, 79, reactorLimit(79))
	require.Equal(t, reactorMaxLimit, reactorLimit(81))
	require.Equal(t, reactorMaxLimit, reactorLimit(math.MaxInt64))
	require.Equal(t, reactorDefaultLimit, reactorLimit(math.MinInt64))
}

// TestMergeReactors_Handles confirms accounts are matched by full handle, ignoring letter case
func TestMergeReactors_Handles(t *testing.T) {

	known := []object.Account{{Acct: "Amy@a.example", ID: "1"}, {Acct: "", ID: "2"}}
	others := []object.Account{{Acct: "amy@A.EXAMPLE", ID: "3"}, {Acct: "bo@b.example", ID: "4"}, {Acct: "BO@b.example", ID: "5"}, {Acct: "", ID: "6"}}

	merged := mergeReactors(known, others)
	require.Len(t, merged, 3)
	require.Equal(t, []string{"1", "2", "4"}, []string{merged[0].ID, merged[1].ID, merged[2].ID}, "a blank handle counts as one account too")

	require.Empty(t, mergeReactors(nil, nil))
	require.Equal(t, known, mergeReactors(known, nil))
	require.Equal(t, []object.Account{{Acct: "x"}}, mergeReactors(nil, []object.Account{{Acct: "x"}, {Acct: "X"}}))
}

// TestListReactors covers the "favourited by" and "boosted by" lists against real responses
func TestListReactors(t *testing.T) {

	site := m1NewSite(t)
	remote := m1NewRemote(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	localStatus, local := site.post(t, alice, "A post people react to", "")
	hidden := m1HiddenArticle(t, site, alice)

	amyURL := remote.actor("amy")
	remoteNote := remote.note("/notes/77", amyURL, "<p>remote</p>", nil)

	// Likes of the local post: a local User, a remote actor, an unreachable one, a repeat, and a blank actor
	site.response(t, vocab.ActivityTypeLike, bob.ProfileURL, local.URL, 1000)
	site.response(t, vocab.ActivityTypeLike, amyURL, local.URL, 2000)
	site.response(t, vocab.ActivityTypeLike, m1DeadURL, local.URL, 3000)
	site.response(t, vocab.ActivityTypeLike, amyURL, local.URL, 4000)
	site.response(t, vocab.ActivityTypeLike, "", local.URL, 5000)
	site.response(t, vocab.ActivityTypeAnnounce, bob.ProfileURL, local.URL, 1500)
	site.response(t, vocab.ActivityTypeLike, bob.ProfileURL, "https://remote.example/other-post", 9000)

	favouritedBy := GetStatus_FavouritedBy(site.server)
	rebloggedBy := GetStatus_RebloggedBy(site.server)

	t.Run("likes are listed newest first, one account per actor", func(t *testing.T) {
		accounts, pageInfo, err := favouritedBy(m1Auth(alice), txn.GetStatus_FavouritedBy{Host: site.host, ID: localStatus.ID})
		require.NoError(t, err)
		require.Len(t, accounts, 3, "the repeat and the blank actor are left out")

		require.Equal(t, "amy", accounts[0].Username)
		require.Equal(t, "Remote amy", accounts[0].DisplayName)
		require.Equal(t, "ghost", accounts[1].Username, "an unreachable actor is listed from its address")
		require.Equal(t, bob.UserID.Hex(), accounts[2].ID)

		require.Equal(t, toot.PageInfo{MaxID: "1000", MinID: "5000"}, pageInfo, "the cursors come from every response, listed or not")
	})

	t.Run("boosts are a separate list", func(t *testing.T) {
		accounts, pageInfo, err := rebloggedBy(m1Auth(alice), txn.GetStatus_RebloggedBy{Host: site.host, ID: localStatus.ID})
		require.NoError(t, err)
		require.Len(t, accounts, 1)
		require.Equal(t, bob.UserID.Hex(), accounts[0].ID)
		require.Equal(t, toot.PageInfo{MaxID: "1500", MinID: "1500"}, pageInfo)
	})

	t.Run("the post can be named by its address, and an anonymous caller may read a public post", func(t *testing.T) {
		accounts, _, err := favouritedBy(model.Authorization{}, txn.GetStatus_FavouritedBy{Host: site.host, ID: local.URL})
		require.NoError(t, err)
		require.Len(t, accounts, 3)
	})

	t.Run("max_id and the limit page the list by response date", func(t *testing.T) {
		accounts, pageInfo, err := favouritedBy(m1Auth(alice), txn.GetStatus_FavouritedBy{Host: site.host, ID: localStatus.ID, MaxID: "3000"})
		require.NoError(t, err)
		require.Len(t, accounts, 2)
		require.Equal(t, "amy", accounts[0].Username)
		require.Equal(t, toot.PageInfo{MaxID: "1000", MinID: "2000"}, pageInfo)

		accounts, pageInfo, err = favouritedBy(m1Auth(alice), txn.GetStatus_FavouritedBy{Host: site.host, ID: localStatus.ID, Limit: 2})
		require.NoError(t, err)
		require.Len(t, accounts, 1, "the two newest responses are the blank actor and amy")
		require.Equal(t, toot.PageInfo{MaxID: "4000", MinID: "5000"}, pageInfo)

		accounts, pageInfo, err = favouritedBy(m1Auth(alice), txn.GetStatus_FavouritedBy{Host: site.host, ID: localStatus.ID, MaxID: "1000"})
		require.NoError(t, err)
		require.Empty(t, accounts)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("a max_id that is not a number is treated as no cursor for the query", func(t *testing.T) {
		accounts, _, err := favouritedBy(m1Auth(alice), txn.GetStatus_FavouritedBy{Host: site.host, ID: localStatus.ID, MaxID: "not-a-number", Limit: -5})
		require.NoError(t, err)
		require.Len(t, accounts, 3)
	})

	t.Run("a post on another server adds that server's own list", func(t *testing.T) {
		site.response(t, vocab.ActivityTypeLike, bob.ProfileURL, remoteNote, 100)
		remote.putJSON("/api/v1/statuses/77/favourited_by", `[
			{"id":"1","username":"zed","acct":"zed","display_name":"Zed","url":"`+remote.url("/@zed")+`"},
			{"id":"2","username":"bob","acct":"bob@elsewhere.example","display_name":"Other Bob","url":"https://elsewhere.example/@bob"}
		]`)

		accounts, pageInfo, err := favouritedBy(m1Auth(alice), txn.GetStatus_FavouritedBy{Host: site.host, ID: model.EncodeRemoteStatusID(remoteNote)})
		require.NoError(t, err)
		require.Len(t, accounts, 3)
		require.Equal(t, bob.UserID.Hex(), accounts[0].ID, "this server's own record comes first")
		require.Equal(t, "zed", accounts[1].Username)
		require.Equal(t, "bob@elsewhere.example", accounts[2].Acct)
		require.NotEmpty(t, accounts[1].Avatar, "a missing picture gets this server's default")
		require.Equal(t, toot.PageInfo{MaxID: "100", MinID: "100"}, pageInfo)
		require.Equal(t, 1, remote.hitCount("/api/v1/statuses/77/favourited_by"))

		// A later page never asks the other server, and neither does a repeat within the cache window
		accounts, _, err = favouritedBy(m1Auth(alice), txn.GetStatus_FavouritedBy{Host: site.host, ID: model.EncodeRemoteStatusID(remoteNote), MaxID: "50"})
		require.NoError(t, err)
		require.Empty(t, accounts)

		_, _, err = favouritedBy(m1Auth(alice), txn.GetStatus_FavouritedBy{Host: site.host, ID: model.EncodeRemoteStatusID(remoteNote)})
		require.NoError(t, err)
		require.Equal(t, 1, remote.hitCount("/api/v1/statuses/77/favourited_by"))

		// The boost list is a different question, which the other server cannot answer here
		accounts, _, err = rebloggedBy(m1Auth(alice), txn.GetStatus_RebloggedBy{Host: site.host, ID: model.EncodeRemoteStatusID(remoteNote)})
		require.NoError(t, err)
		require.Empty(t, accounts)
		require.Equal(t, 1, remote.hitCount("/api/v1/statuses/77/reblogged_by"))
	})

	t.Run("an ID that names nothing is not found", func(t *testing.T) {
		for _, id := range []string{"", "not-an-id", primitive.NewObjectID().Hex(), "p_!!!", "\xff"} {
			accounts, pageInfo, err := favouritedBy(m1Auth(alice), txn.GetStatus_FavouritedBy{Host: site.host, ID: id})
			require.True(t, derp.IsNotFound(err), "%q", id)
			require.Nil(t, accounts)
			require.Equal(t, toot.PageInfo{}, pageInfo)
		}
	})

	t.Run("a post the caller may not view lists nobody and fails", func(t *testing.T) {
		site.response(t, vocab.ActivityTypeLike, alice.ProfileURL, hidden.URL, 100)

		accounts, _, err := favouritedBy(m1Auth(bob), txn.GetStatus_FavouritedBy{Host: site.host, ID: hidden.StreamID.Hex()})
		m1RequireFailure(t, err, "Finding post")
		require.True(t, derp.IsForbidden(err))
		require.Nil(t, accounts)

		targetURL, err := reactionTargetURL(site.factory, session, m1Auth(alice), hidden.StreamID.Hex())
		require.NoError(t, err, "its author may")
		require.Equal(t, hidden.URL, targetURL)
	})

	t.Run("reactionTargetURL resolves each kind of ID", func(t *testing.T) {
		newsItem := site.newsItem(t, bob, remoteNote, amyURL, 10)

		targetURL, err := reactionTargetURL(site.factory, session, m1Auth(bob), newsItem.NewsItemID.Hex())
		require.NoError(t, err)
		require.Equal(t, remoteNote, targetURL)

		targetURL, err = reactionTargetURL(site.factory, session, m1Auth(alice), newsItem.NewsItemID.Hex())
		require.True(t, derp.IsNotFound(err), "another User's NewsItem is never a way in")
		require.Empty(t, targetURL)

		targetURL, err = reactionTargetURL(site.factory, session, m1Auth(bob), "")
		require.True(t, derp.IsNotFound(err))
		require.Empty(t, targetURL)
	})

	t.Run("an unknown host is refused", func(t *testing.T) {
		_, _, err := favouritedBy(m1Auth(alice), txn.GetStatus_FavouritedBy{Host: "unknown.example", ID: localStatus.ID})
		m1RequireFailure(t, err, "Unrecognized Domain")
		require.Equal(t, "handler.mastodon.GetStatus_FavouritedBy", derp.Location(err))

		_, _, err = rebloggedBy(m1Auth(alice), txn.GetStatus_RebloggedBy{Host: "unknown.example", ID: localStatus.ID})
		m1RequireFailure(t, err, "Unrecognized Domain")
		require.Equal(t, "handler.mastodon.GetStatus_RebloggedBy", derp.Location(err))
	})

	t.Run("a closed database fails the query", func(t *testing.T) {
		closed := m1ClosedSite(t)
		accounts, _, err := favouritedBy(m1Auth(alice), txn.GetStatus_FavouritedBy{Host: site.host, ID: localStatus.ID})
		require.NoError(t, err)
		require.NotEmpty(t, accounts)

		accounts, _, err = GetStatus_FavouritedBy(closed.server)(m1Auth(alice), txn.GetStatus_FavouritedBy{Host: closed.host, ID: localStatus.ID})

		// This looks wrong: a lost database is reported as a post that does not exist
		m1RequireFailure(t, err, "Finding post")
		require.True(t, derp.IsNotFound(err))
		require.Nil(t, accounts)
	})
}

// FuzzReactorLimit confirms every limit lands inside Mastodon's range
func FuzzReactorLimit(f *testing.F) {

	for _, seed := range []int64{0, -1, 1, 40, 80, 81, math.MaxInt64, math.MinInt64} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, limit int64) {
		result := reactorLimit(limit)
		require.GreaterOrEqual(t, result, 1)
		require.LessOrEqual(t, result, reactorMaxLimit)
	})
}

// FuzzMergeReactors confirms the merged list keeps every known account and never repeats a new handle
func FuzzMergeReactors(f *testing.F) {

	f.Add("amy@a.example,bo@b.example", "AMY@a.example,cy@c.example,cy@c.example")
	f.Add("", "")
	f.Add(",,", ",")
	f.Add("\xff", "\xff,İ,i̇")

	f.Fuzz(func(t *testing.T, knownHandles string, otherHandles string) {

		toAccounts := func(handles string) []object.Account {
			result := []object.Account{}
			for _, handle := range strings.Split(handles, ",") {
				result = append(result, object.Account{Acct: handle})
			}
			return result
		}

		known := toAccounts(knownHandles)
		merged := mergeReactors(known, toAccounts(otherHandles))

		require.GreaterOrEqual(t, len(merged), len(known))
		require.Equal(t, known, merged[:len(known)], "the known accounts lead, unchanged")

		seen := map[string]bool{}

		for _, account := range merged[len(known):] {
			key := strings.ToLower(account.Acct)
			require.False(t, seen[key], "an added handle appears once")
			seen[key] = true
		}
	})
}
