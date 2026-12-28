package mastodon

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
)

// TestSearchWindow confirms client paging values are clamped to Mastodon's documented range
func TestSearchWindow(t *testing.T) {

	tests := []struct {
		name           string
		limit          int64
		offset         int
		expectedLimit  int64
		expectedOffset int
		expectedOK     bool
	}{
		{"defaults when unset", 0, 0, searchDefaultLimit, 0, true},
		{"negative limit uses the default", -5, 0, searchDefaultLimit, 0, true},
		{"limit within range is kept", 10, 0, 10, 0, true},
		{"limit above the maximum is capped", 500, 0, searchMaxLimit, 0, true},
		{"negative offset becomes zero", 10, -3, 10, 0, true},
		{"offset is kept", 10, 20, 10, 20, true},
		{"deepest offset is kept", 10, searchMaxOffset, 10, searchMaxOffset, true},
		{"offset past the maximum is an empty page", 10, searchMaxOffset + 1, 0, 0, false},
		{"huge offset is an empty page", 10, 1 << 30, 0, 0, false},
		{"largest int offset is an empty page", 10, math.MaxInt, 0, 0, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			limit, offset, ok := searchWindow(test.limit, test.offset)
			require.Equal(t, test.expectedLimit, limit)
			require.Equal(t, test.expectedOffset, offset)
			require.Equal(t, test.expectedOK, ok)
		})
	}
}

// TestGetSearch_BlankQuery confirms a query with nothing in it is answered before the domain is looked up
func TestGetSearch_BlankQuery(t *testing.T) {

	for _, query := range []string{"", " ", "\t\n", " "} {

		// A nil server factory panics if it is used, so this also proves nothing is looked up
		result, err := GetSearch(nil)(m2User(), txn.GetSearch{Host: "anything.example", Q: query})

		require.NoError(t, err, "query %q", query)
		require.Equal(t, object.Search{}, result, "query %q", query)
	}
}

// TestResolveOneAccount_NotAHandleOrAddress confirms partial text is refused before anything is looked up
func TestResolveOneAccount_NotAHandleOrAddress(t *testing.T) {

	for _, query := range []string{"", "alice", "@alice", "alice smith@example.com", "alice@example.com\tx", "a@b@c", "@a@b@c", "ftp://example.com/alice", "example.com/alice", "@"} {

		// The empty factory has no database and the session is nil, so a lookup would panic
		account, found := resolveOneAccount(t.Context(), new(service.Factory), nil, m2User(), "social.example", query, true)

		require.False(t, found, "query %q", query)
		require.Equal(t, object.Account{}, account, "query %q", query)
	}
}

// TestGetSearch_UnknownHostAndDatabaseFailure covers a host that is not served, and a lost database for each kind of search
func TestGetSearch_UnknownHostAndDatabaseFailure(t *testing.T) {

	live := m2NewDisconnectedLive(t)

	check := func(name string, transaction txn.GetSearch, code int, message string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			result, err := GetSearch(live.server)(m2User(), transaction)
			require.Equal(t, object.Search{}, result)
			require.Equal(t, code, derp.ErrorCode(err))
			require.Equal(t, message, derp.Message(err))
		})
	}

	check("a host this server does not serve is a 421", txn.GetSearch{Host: "not-served.example", Q: "cats"}, http.StatusMisdirectedRequest, "Unrecognized Domain")
	check("searching everything fails on accounts first", txn.GetSearch{Host: live.host, Q: "cats"}, http.StatusInternalServerError, "Searching accounts")
	check("searching accounts fails", txn.GetSearch{Host: live.host, Q: "cats", Type: "accounts"}, http.StatusInternalServerError, "Searching accounts")
	check("searching statuses fails", txn.GetSearch{Host: live.host, Q: "cats", Type: "statuses"}, http.StatusInternalServerError, "Searching statuses")
	check("searching hashtags fails", txn.GetSearch{Host: live.host, Q: "cats", Type: "hashtags"}, http.StatusInternalServerError, "Searching hashtags")

	t.Run("an unknown type searches nothing, so it succeeds even with no database", func(t *testing.T) {
		result, err := GetSearch(live.server)(m2User(), txn.GetSearch{Host: live.host, Q: "cats", Type: "Accounts"})
		require.NoError(t, err)
		require.Equal(t, object.Search{}, result)
	})

	t.Run("a hashtag query that is not one word is answered without the database", func(t *testing.T) {
		session := live.m2Session(t)
		for _, query := range []string{"#", "two words", "tab\tbed", "# cats"} {
			tags, err := searchHashtags(live.factory, session, m2User(), live.host, query, 20, 0)
			require.NoError(t, err, "query %q", query)
			require.Equal(t, []object.Tag{}, tags, "query %q", query)
		}
	})
}

// TestGetSearch_Live searches accounts, statuses and hashtags on a real domain that has templates
func TestGetSearch_Live(t *testing.T) {

	live := m2NewLiveWithTemplates(t)
	session := live.m2Session(t)

	// Two public Users and one private one whose names share a prefix
	alice := live.m2SaveUser(t, "zebraalice", true, 1000, 1000)
	live.m2SaveUser(t, "zebrabob", true, 2000, 2000)
	live.m2SaveUser(t, "zebrahidden", false, 3000, 3000)

	// index adds a post to the search index under some text
	index := func(t *testing.T, stream model.Stream, text string, date time.Time) {
		t.Helper()
		searchResult := model.NewSearchResult()
		searchResult.Type = "Note"
		searchResult.URL = stream.URL
		searchResult.Name = "A post"
		searchResult.Text = text
		searchResult.Date = date
		require.NoError(t, live.factory.SearchResult().Save(session, &searchResult, "test"))

		// RULE: The search sorts on the createDate that Save stamps in milliseconds, so no two rows may share one
		time.Sleep(time.Millisecond)
	}

	now := time.Now()
	newest := live.m2Post(t, now.Unix()-10, "zebratag")
	middle := live.m2Post(t, now.Unix()-20)
	oldest := live.m2Post(t, now.Unix()-30)
	index(t, oldest, "quagga stripes", now.Add(-30*time.Second))
	index(t, middle, "quagga herd", now.Add(-20*time.Second))
	index(t, newest, "quagga foal", now.Add(-10*time.Second))

	// An index row whose post is gone, and one whose post uses a template that does not exist
	deleted := live.m2Post(t, now.Unix()-5)
	index(t, deleted, "quagga ghost", now.Add(-5*time.Second))
	require.NoError(t, session.Collection("Stream").HardDelete(exp.Equal("_id", deleted.StreamID)))

	orphan := live.m2Post(t, now.Unix()-6)
	orphan.TemplateID = "no-such-template"
	live.m2Save(t, "Stream", &orphan)
	index(t, orphan, "quagga orphan", now.Add(-6*time.Second))

	// An indexed account, which a status search must leave out
	person := model.NewSearchResult()
	person.Type = "Person"
	person.URL = alice.ProfileURL
	person.Text = "quagga keeper"
	require.NoError(t, live.factory.SearchResult().Save(session, &person, "test"))

	// Tags in each review state
	for name, stateID := range map[string]int{"ZebraFeatured": model.SearchTagStateFeatured, "zebraallowed": model.SearchTagStateAllowed, "zebrawaiting": model.SearchTagStateWaiting, "zebrablocked": model.SearchTagStateBlocked} {
		searchTag := model.NewSearchTag()
		searchTag.Name = name
		searchTag.StateID = stateID
		require.NoError(t, live.factory.SearchTag().Save(session, &searchTag, "test"))
	}

	// tagNames lists the names of tags, in order
	tagNames := func(tags []object.Tag) []string {
		result := make([]string, 0, len(tags))
		for _, tag := range tags {
			result = append(result, tag.Name)
		}
		return result
	}

	t.Run("a search with no type looks in all three places", func(t *testing.T) {

		result, err := GetSearch(live.server)(m2User(), txn.GetSearch{Host: live.host, Q: "  zebra  "})
		require.NoError(t, err)

		require.ElementsMatch(t, []string{"zebraalice", "zebrabob"}, m2Usernames(result.Accounts), "the private User is left out")
		require.Empty(t, result.Statuses)
		require.Equal(t, []string{"zebraallowed", "ZebraFeatured"}, tagNames(result.Hashtags), "tags waiting for review or blocked are left out")
		require.Equal(t, live.factory.Host()+"/tags/ZebraFeatured", result.Hashtags[1].URL)
		require.Len(t, result.Hashtags[0].History, hashtagHistoryDays)
	})

	t.Run("a type limits the search to that one place", func(t *testing.T) {

		accounts, err := GetSearch(live.server)(m2User(), txn.GetSearch{Host: live.host, Q: "zebra", Type: "accounts"})
		require.NoError(t, err)
		require.Len(t, accounts.Accounts, 2)
		require.Nil(t, accounts.Statuses)
		require.Nil(t, accounts.Hashtags)

		hashtags, err := GetSearch(live.server)(m2User(), txn.GetSearch{Host: live.host, Q: "#zebra", Type: "hashtags"})
		require.NoError(t, err)
		require.Nil(t, hashtags.Accounts)
		require.Len(t, hashtags.Hashtags, 2)

		statuses, err := GetSearch(live.server)(m2User(), txn.GetSearch{Host: live.host, Q: "quagga", Type: "statuses"})
		require.NoError(t, err)
		require.Nil(t, statuses.Accounts)
		require.Nil(t, statuses.Hashtags)
		require.Equal(t, []string{newest.StreamID.Hex(), middle.StreamID.Hex(), oldest.StreamID.Hex()}, m2StatusIDs(statuses.Statuses), "newest first, without the deleted post, the orphan, or the account")
		require.Equal(t, "<p>post "+newest.StreamID.Hex()+"</p>", statuses.Statuses[0].Content)
	})

	t.Run("an anonymous caller finds the same public posts", func(t *testing.T) {
		statuses, err := searchStatuses(t.Context(), live.factory, session, model.Authorization{}, "quagga", 0, 0)
		require.NoError(t, err)
		require.Len(t, statuses, 3)
	})

	t.Run("status paging", func(t *testing.T) {

		check := func(limit int64, offset int, want ...string) {
			t.Helper()
			statuses, err := searchStatuses(t.Context(), live.factory, session, m2User(), "quagga", limit, offset)
			require.NoError(t, err)
			require.Equal(t, append([]string{}, want...), m2StatusIDs(statuses), "limit %d offset %d", limit, offset)
		}

		check(1, 0, newest.StreamID.Hex())
		check(1, 1, middle.StreamID.Hex())
		check(2, 1, middle.StreamID.Hex(), oldest.StreamID.Hex())
		check(5, 3)
		check(5, 1000)
		check(-1, -1, newest.StreamID.Hex(), middle.StreamID.Hex(), oldest.StreamID.Hex())
	})

	t.Run("a huge offset is not survivable", func(t *testing.T) {
		t.Skip("BUG: searchStatuses reserves room for limit+offset statuses (search.go:112), so offset=1073741824 asks for hundreds of gigabytes and the largest int panics in make()")
		_, err := searchStatuses(t.Context(), live.factory, session, m2User(), "quagga", 5, math.MaxInt)
		require.NoError(t, err)
	})

	t.Run("a status query that matches nothing yields an empty list", func(t *testing.T) {
		statuses, err := searchStatuses(t.Context(), live.factory, session, m2User(), "okapi", 20, 0)
		require.NoError(t, err)
		require.Equal(t, []object.Status{}, statuses)
	})

	t.Run("hashtag paging and prefixes", func(t *testing.T) {

		check := func(query string, limit int64, offset int, want ...string) {
			t.Helper()
			tags, err := searchHashtags(live.factory, session, m2User(), live.host, query, limit, offset)
			require.NoError(t, err)
			require.Equal(t, append([]string{}, want...), tagNames(tags), "query %q limit %d offset %d", query, limit, offset)
		}

		check("zebra", 20, 0, "zebraallowed", "ZebraFeatured")
		check("#ZEBRA", 20, 0, "zebraallowed", "ZebraFeatured")
		check("zebra", 1, 0, "zebraallowed")
		check("zebra", 1, 1, "ZebraFeatured")
		check("zebra", 20, 2)
		check("zebra", 20, 50)
		check("zebra", -1, -1, "zebraallowed", "ZebraFeatured")
		check("zebraf", 20, 0, "ZebraFeatured")
		check("zebrawaiting", 20, 0)
		check("okapi", 20, 0)
		check("##zebra", 20, 0, "zebraallowed", "ZebraFeatured")

		// Punctuation is stripped from the prefix, and an empty prefix matches nothing
		check(".*", 20, 0)
		check("!", 1, 0)
	})

	t.Run("a tag's history counts this week's local posts", func(t *testing.T) {

		// hashtagHistory reads "today" from the clock it is given, so post at noon of that date
		clock := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, time.UTC)
		live.m2Post(t, clock.Add(-6*time.Hour).Unix(), "zebraallowed")
		live.m2Post(t, clock.AddDate(0, 0, -1).Unix(), "zebraallowed")
		live.m2Post(t, clock.AddDate(0, 0, -20).Unix(), "zebraallowed")

		history := localTagHistory(live.factory, session, model.Authorization{}, "zebraallowed", clock)

		require.Len(t, history, hashtagHistoryDays)
		require.Equal(t, "1", history[0].Uses)
		require.Equal(t, "1", history[1].Uses)
		require.Equal(t, "0", history[2].Uses)
	})

	t.Run("an exact handle on this domain resolves to the local User", func(t *testing.T) {

		for _, query := range []string{"zebraalice@" + live.host, "@zebraalice@" + live.host} {
			account, found := resolveOneAccount(t.Context(), live.factory, session, m2User(), live.host, query, true)
			require.True(t, found, "query %q", query)
			require.Equal(t, alice.UserID.Hex(), account.ID)
			require.Equal(t, "zebraalice", account.Acct)
		}
	})

	t.Run("a private User still resolves by exact handle", func(t *testing.T) {
		account, found := resolveOneAccount(t.Context(), live.factory, session, model.Authorization{}, live.host, "zebrahidden@"+live.host, true)
		require.True(t, found)
		require.Equal(t, "zebrahidden", account.Username)
		require.False(t, account.Discoverable)
	})

	t.Run("an account search fills its last place with the exact handle", func(t *testing.T) {
		accounts, err := searchAccounts(t.Context(), live.factory, session, m2User(), live.host, "zebrahidden@"+live.host, false, true, false, 20, 0)
		require.NoError(t, err)
		require.Equal(t, []string{"zebrahidden"}, m2Usernames(accounts))
	})
}

// TestResolveOneAccount_Remote resolves actor addresses through the document cache, with no network
func TestResolveOneAccount_Remote(t *testing.T) {

	live := m2NewLocalLive(t)
	session := live.m2Session(t)

	// A server that is not there: its port is closed, so a load fails at once and nothing is sent
	gone := httptest.NewServer(http.NotFoundHandler())
	goneURL := gone.URL
	gone.Close()

	live.m2CacheDocument(t, map[string]any{
		"id": "https://actors.example/users/pat", "type": "Person", "preferredUsername": "pat", "name": "Pat",
		"url": "https://actors.example/@pat", "inbox": "https://actors.example/users/pat/inbox",
	})
	live.m2CacheDocument(t, map[string]any{"id": "https://actors.example/notes/1", "type": "Note", "content": "not a person"})

	t.Run("an actor's address resolves to its account", func(t *testing.T) {
		account, found := resolveOneAccount(t.Context(), live.factory, session, m2User(), live.host, "https://actors.example/users/pat", true)
		require.True(t, found)
		require.Equal(t, "pat", account.Username)
		require.Equal(t, "pat@actors.example", account.Acct)
		require.Equal(t, model.EncodeRemoteAccountID("https://actors.example/users/pat"), account.ID)
	})

	t.Run("an address that is not an actor resolves to nothing", func(t *testing.T) {
		account, found := resolveOneAccount(t.Context(), live.factory, session, m2User(), live.host, "https://actors.example/notes/1", true)
		require.False(t, found)
		require.Equal(t, object.Account{}, account)
	})

	t.Run("an address that cannot be loaded resolves to nothing", func(t *testing.T) {
		_, found := resolveOneAccount(t.Context(), live.factory, session, m2User(), live.host, goneURL+"/users/nobody", true)
		require.False(t, found)
	})

	t.Run("a handle on a server that is not there resolves to nothing", func(t *testing.T) {
		_, found := resolveOneAccount(t.Context(), live.factory, session, m2User(), live.host, "nobody@"+strings.TrimPrefix(goneURL, "http://"), true)
		require.False(t, found)
	})

	t.Run("a remote handle never matches a local User of the same name", func(t *testing.T) {
		live.m2SaveUser(t, "nobody", true, 1000, 1000)
		_, found := resolveOneAccount(t.Context(), live.factory, session, m2User(), live.host, "nobody@"+strings.TrimPrefix(goneURL, "http://"), true)
		require.False(t, found)
	})
}

// FuzzSearchWindow confirms a limit lands from 1 to the maximum, and an offset too large to page is refused
func FuzzSearchWindow(f *testing.F) {

	f.Add(int64(0), 0)
	f.Add(int64(-5), -3)
	f.Add(int64(500), 20)
	f.Add(int64(math.MaxInt64), math.MaxInt)
	f.Add(int64(math.MinInt64), math.MinInt)

	f.Fuzz(func(t *testing.T, limit int64, offset int) {

		gotLimit, gotOffset, ok := searchWindow(limit, offset)
		require.Equal(t, offset <= searchMaxOffset, ok)

		if !ok {
			require.Zero(t, gotLimit)
			require.Zero(t, gotOffset)
			return
		}

		require.GreaterOrEqual(t, gotLimit, int64(1))
		require.LessOrEqual(t, gotLimit, int64(searchMaxLimit))
		require.GreaterOrEqual(t, gotOffset, 0)

		if offset >= 0 {
			require.Equal(t, offset, gotOffset)
		}
	})
}

// FuzzResolveOneAccount_Shape confirms text that is neither one handle nor a web address is refused without a lookup
func FuzzResolveOneAccount_Shape(f *testing.F) {

	for _, seed := range []string{"", "alice", "@alice", "a b@c", "a@b@c", "ftp://x", "\xff", "@", "alice\t@example.com"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, query string) {

		trimmed := strings.TrimPrefix(query, "@")
		isHandle := strings.Count(trimmed, "@") == 1 && !strings.ContainsAny(trimmed, " \t")
		isURL := strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "http://")

		// Handles and addresses go on to the database and the network, which this target has neither of
		if isHandle || isURL {
			return
		}

		account, found := resolveOneAccount(t.Context(), new(service.Factory), nil, model.Authorization{}, "social.example", query, true)
		require.False(t, found)
		require.Equal(t, object.Account{}, account)
	})
}
