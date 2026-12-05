package mastodon

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// newSuggestionTestUser returns a public User on the test server
func newSuggestionTestUser(username string, followers int) model.User {
	user := model.NewUser()
	user.UserID = primitive.NewObjectID()
	user.Username = username
	user.ProfileURL = "https://social.example/@" + username
	user.FollowerCount = followers
	return user
}

// newSuggestionTestFilter returns a filter for the viewer with nothing ruled out
func newSuggestionTestFilter(viewerID primitive.ObjectID) suggestionFilter {
	return suggestionFilter{
		viewerID: viewerID,
		followed: map[string]bool{},
		hidden:   map[string]bool{},
		blockers: map[primitive.ObjectID]bool{},
	}
}

// TestSuggestionsLimit keeps the limit within Mastodon's bounds
func TestSuggestionsLimit(t *testing.T) {
	require.Equal(t, suggestionsDefault, suggestionsLimit(0))
	require.Equal(t, suggestionsDefault, suggestionsLimit(-3))
	require.Equal(t, 5, suggestionsLimit(5))
	require.Equal(t, suggestionsMax, suggestionsLimit(500))
}

// TestHasReadScope accepts the broad read scope or the accounts one, and nothing else
func TestHasReadScope(t *testing.T) {
	require.True(t, hasReadScope([]string{"read", "write"}))
	require.True(t, hasReadScope([]string{"read:accounts"}))
	require.False(t, hasReadScope([]string{"write", "read:statuses"}))
	require.False(t, hasReadScope(nil))
}

// TestSuggestionFilter_Allows rules out the viewer, moved accounts, follows, blockers, and blocked or muted accounts and servers
func TestSuggestionFilter_Allows(t *testing.T) {

	viewer := newSuggestionTestUser("viewer", 0)
	alice := newSuggestionTestUser("alice", 0)

	// A stranger is welcome
	filter := newSuggestionTestFilter(viewer.UserID)
	require.True(t, filter.allows(&alice))

	// The viewer is never suggested to themselves
	require.False(t, filter.allows(&viewer))

	// An account that has moved away is skipped
	moved := alice
	moved.MovedTo = "https://elsewhere.example/@alice"
	require.False(t, filter.allows(&moved))

	// Already followed
	filter = newSuggestionTestFilter(viewer.UserID)
	filter.followed[alice.ProfileURL] = true
	require.False(t, filter.allows(&alice))

	// Alice blocks the viewer
	filter = newSuggestionTestFilter(viewer.UserID)
	filter.blockers[alice.UserID] = true
	require.False(t, filter.allows(&alice))

	// The viewer blocks or mutes Alice
	filter = newSuggestionTestFilter(viewer.UserID)
	filter.hidden[model.RuleMatchKey(model.RuleTypeActor, alice.ProfileURL)] = true
	require.False(t, filter.allows(&alice))

	// The viewer blocks Alice's whole server
	filter = newSuggestionTestFilter(viewer.UserID)
	filter.hidden[model.RuleMatchKey(model.RuleTypeDomain, "social.example")] = true
	require.False(t, filter.allows(&alice))
}

// TestHidingMatchKeys keeps only unexpired BLOCK and MUTE Rules
func TestHidingMatchKeys(t *testing.T) {

	rules := []model.RuleSummary{
		{MatchKey: "block", Action: model.RuleActionBlock},
		{MatchKey: "mute", Action: model.RuleActionMute},
		{MatchKey: "label", Action: model.RuleActionLabel},
		{MatchKey: "expired", Action: model.RuleActionBlock, ExpireDate: 500},
		{MatchKey: "expiring", Action: model.RuleActionMute, ExpireDate: 2000},
	}

	require.Equal(t, map[string]bool{"block": true, "mute": true, "expiring": true}, hidingMatchKeys(rules, 1000))
}

// TestSortSuggestions puts the most-followed first, then the most recent poster
func TestSortSuggestions(t *testing.T) {

	picks := []suggestionPick{
		{user: newSuggestionTestUser("quiet", 5), newest: 100},
		{user: newSuggestionTestUser("popular", 50), newest: 10},
		{user: newSuggestionTestUser("chatty", 5), newest: 300},
	}

	sortSuggestions(picks)

	names := []string{picks[0].user.Username, picks[1].user.Username, picks[2].user.Username}
	require.Equal(t, []string{"popular", "chatty", "quiet"}, names)
}

// TestSuggestionsLimit_Extremes confirms the clamp holds at the ends of the integer range
func TestSuggestionsLimit_Extremes(t *testing.T) {

	require.Equal(t, 1, suggestionsLimit(1))
	require.Equal(t, suggestionsMax, suggestionsLimit(suggestionsMax+1))
	require.Equal(t, suggestionsMax, suggestionsLimit(math.MaxInt))
	require.Equal(t, suggestionsDefault, suggestionsLimit(math.MinInt))
}

// TestActiveRules confirms only a Rule with a past expiry is dropped, and the input is left alone
func TestActiveRules(t *testing.T) {

	rules := []model.RuleSummary{
		{MatchKey: "never expires", ExpireDate: 0},
		{MatchKey: "expired", ExpireDate: 99},
		{MatchKey: "expires now", ExpireDate: 100},
		{MatchKey: "expires later", ExpireDate: 101},
		{MatchKey: "negative date", ExpireDate: -1},
	}

	active := activeRules(rules, 100)
	keys := make([]string, len(active))

	for index, rule := range active {
		keys[index] = rule.MatchKey
	}

	require.Equal(t, []string{"never expires", "expires now", "expires later", "negative date"}, keys, "a Rule expiring this second still holds")
	require.Len(t, rules, 5, "the caller's list is untouched")
	require.Equal(t, "expired", rules[1].MatchKey)

	require.Empty(t, activeRules(nil, 100))
}

// TestSuggestions covers the suggestion endpoints against real Users, posts, follows and Rules
func TestSuggestions(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)

	// member saves a public User with a follower count, and gives them a recent post unless told otherwise
	member := func(username string, followers int, posts bool) model.User {
		user := site.user(t, username)
		user.FollowerCount = followers
		m1Save(t, session, "User", &user)

		if posts {
			site.post(t, user, "A recent post by "+username, "")
		}

		return user
	}

	viewer := member("viewer", 1000, true)
	popular := member("popular", 500, true)
	member("middling", 50, true)
	obscure := member("obscure", 5, true)
	member("silent", 900, false)
	followed := member("followed", 800, true)
	blocked := member("blocked", 700, true)
	muted := member("muted", 600, true)
	blocker := member("blocker", 400, true)
	expiredBlocker := member("expiredblocker", 3, true)

	moved := member("moved", 300, true)
	moved.MovedTo = "https://elsewhere.example/@moved"
	m1Save(t, session, "User", &moved)

	private := member("private", 950, true)
	private.IsPublic = false
	m1Save(t, session, "User", &private)

	// A User whose only post is two months old
	stale := member("stale", 850, false)
	_, oldPost := site.post(t, stale, "An old post", "")
	oldPost.PublishDate = time.Now().AddDate(0, 0, -60).Unix()
	m1Save(t, session, "Stream", &oldPost)

	site.following(t, viewer, followed.ProfileURL, "Followed", "@followed")
	m1ActorRule(t, site, viewer.UserID, model.RuleActionBlock, blocked.ProfileURL)
	m1ActorRule(t, site, viewer.UserID, model.RuleActionMute, muted.ProfileURL)
	m1ActorRule(t, site, blocker.UserID, model.RuleActionBlock, viewer.ProfileURL)

	lapsed := m1ActorRule(t, site, expiredBlocker.UserID, model.RuleActionBlock, viewer.ProfileURL)
	lapsed.ExpireDate = time.Now().Add(-time.Hour).Unix()
	m1Save(t, session, "Rule", &lapsed)

	usernames := func(picks []object.Suggestion) []string {
		result := make([]string, len(picks))
		for index, pick := range picks {
			result[index] = pick.Account.Username
		}
		return result
	}

	t.Run("active public Users are suggested, most followed first, minus everyone ruled out", func(t *testing.T) {
		picks, err := GetSuggestions(site.server)(m1Auth(viewer), txn.GetSuggestions{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, []string{"popular", "middling", "obscure", "expiredblocker"}, usernames(picks))

		require.Equal(t, suggestionSourceLocal, picks[0].Source)
		require.Equal(t, popular.UserID.Hex(), picks[0].Account.ID)
		require.Equal(t, 1, picks[0].Account.StatusesCount)
		require.NotEmpty(t, picks[0].Account.LastStatusAt)
	})

	t.Run("another caller gets a list of their own, including the first caller", func(t *testing.T) {
		picks, err := GetSuggestions(site.server)(m1Auth(obscure), txn.GetSuggestions{Host: site.host, Limit: 3})
		require.NoError(t, err)
		require.Equal(t, []string{"viewer", "followed", "blocked"}, usernames(picks))
	})

	t.Run("the limit is applied after filtering, from a pool three times its size", func(t *testing.T) {
		picks, err := GetSuggestions(site.server)(m1Auth(viewer), txn.GetSuggestions{Host: site.host, Limit: 1})
		require.NoError(t, err)
		require.Empty(t, picks, "the three most-followed public Users are the viewer, the silent one and the stale one")

		picks, err = GetSuggestions(site.server)(m1Auth(viewer), txn.GetSuggestions{Host: site.host, Limit: 3})
		require.NoError(t, err)
		require.Equal(t, []string{"popular"}, usernames(picks), "nine candidates are read, and only one survives")

		for _, limit := range []int{0, -1, 500} {
			picks, err = GetSuggestions(site.server)(m1Auth(viewer), txn.GetSuggestions{Host: site.host, Limit: limit})
			require.NoError(t, err)
			require.Len(t, picks, 4)
		}
	})

	t.Run("a caller who is not a User gets an error", func(t *testing.T) {
		for _, auth := range []model.Authorization{{}, {UserID: primitive.NewObjectID()}} {
			picks, err := GetSuggestions(site.server)(auth, txn.GetSuggestions{Host: site.host})
			m1RequireFailure(t, err, "Loading user")
			require.True(t, derp.IsNotFound(err))
			require.Nil(t, picks)
		}
	})

	t.Run("loadSuggestionFilter asks nothing when there are no candidates, and reports a failed query", func(t *testing.T) {
		filter, err := loadSuggestionFilter(site.factory, site.deadSession(t), &viewer, nil)
		require.NoError(t, err)
		require.Equal(t, viewer.UserID, filter.viewerID)
		require.Empty(t, filter.followed)
		require.Empty(t, filter.hidden)
		require.Empty(t, filter.blockers)

		_, err = loadSuggestionFilter(site.factory, site.deadSession(t), &viewer, []model.User{popular})
		m1RequireFailure(t, err, "Querying follows")
	})

	t.Run("loadSuggestionFilter records follows, hidden keys and blockers", func(t *testing.T) {
		filter, err := loadSuggestionFilter(site.factory, session, &viewer, []model.User{popular, followed, blocked, muted, blocker, expiredBlocker})
		require.NoError(t, err)
		require.Equal(t, map[string]bool{followed.ProfileURL: true}, filter.followed)
		require.Equal(t, map[primitive.ObjectID]bool{blocker.UserID: true}, filter.blockers, "an expired block no longer counts")
		require.Len(t, filter.hidden, 2)
		require.True(t, filter.hidden[model.RuleMatchKey(model.RuleTypeActor, blocked.ProfileURL)])
		require.True(t, filter.hidden[model.RuleMatchKey(model.RuleTypeActor, muted.ProfileURL)])
	})

	t.Run("removing a suggestion does nothing, for anyone", func(t *testing.T) {
		_, err := DeleteSuggestion(nil)(model.Authorization{}, txn.DeleteSuggestion{AccountID: popular.UserID.Hex()})
		require.NoError(t, err)

		picks, err := GetSuggestions(site.server)(m1Auth(viewer), txn.GetSuggestions{Host: site.host})
		require.NoError(t, err)
		require.Len(t, picks, 4, "the dismissed account is still suggested")
	})

	t.Run("an unknown host is refused", func(t *testing.T) {
		_, err := GetSuggestions(site.server)(m1Auth(viewer), txn.GetSuggestions{Host: "unknown.example"})
		m1RequireFailure(t, err, "Unrecognized Domain")
	})

	t.Run("a closed database fails the User load", func(t *testing.T) {
		closed := m1ClosedSite(t)
		_, err := GetSuggestions(closed.server)(m1Auth(viewer), txn.GetSuggestions{Host: closed.host})
		m1RequireFailure(t, err, "Loading user")
		require.False(t, derp.IsNotFound(err))
	})

	// The older endpoint authorizes the request itself, so it is driven through echo with a real token
	v1 := func(target string, token string) (*httptest.ResponseRecorder, error) {
		recorder := httptest.NewRecorder()
		ctx := echo.New().NewContext(site.request(http.MethodGet, target, token), recorder)
		return recorder, GetSuggestions_V1(site.server)(ctx)
	}

	t.Run("v1 lists just the accounts, for a token with the read scope", func(t *testing.T) {
		for _, scope := range []string{"read", "read:accounts write"} {
			recorder, err := v1("/api/v1/suggestions", site.token(t, viewer, scope))
			require.NoError(t, err, scope)
			require.Equal(t, http.StatusOK, recorder.Code)

			accounts := []object.Account{}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &accounts))
			require.Len(t, accounts, 4)
			require.Equal(t, "popular", accounts[0].Username)
		}
	})

	t.Run("v1 reads the limit from the query, ignoring one that is not a number", func(t *testing.T) {
		token := site.token(t, viewer, "read")

		recorder, err := v1("/api/v1/suggestions?limit=3", token)
		require.NoError(t, err)
		require.JSONEq(t, `["popular"]`, m1Usernames(t, recorder.Body.Bytes()))

		for _, limit := range []string{"", "abc", "-4", "0", "99999999999999999999", "2.5"} {
			recorder, err = v1("/api/v1/suggestions?limit="+limit, token)
			require.NoError(t, err, limit)
			require.JSONEq(t, `["popular","middling","obscure","expiredblocker"]`, m1Usernames(t, recorder.Body.Bytes()), limit)
		}
	})

	t.Run("v1 answers an empty array, not null, when nobody qualifies", func(t *testing.T) {
		recorder, err := v1("/api/v1/suggestions?limit=1", site.token(t, viewer, "read"))
		require.NoError(t, err)
		require.JSONEq(t, `[]`, recorder.Body.String())
	})

	t.Run("v1 refuses a request with no token, a garbled one, or one without the read scope", func(t *testing.T) {
		_, err := v1("/api/v1/suggestions", "")
		m1RequireFailure(t, err, "Authorizing request")
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))

		_, err = v1("/api/v1/suggestions", "not.a.token")
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))

		_, err = v1("/api/v1/suggestions", site.token(t, viewer, "write"))
		require.True(t, derp.IsForbidden(err))
		require.Equal(t, "Token lacks the read scope", derp.Message(err))
	})

	t.Run("v1 refuses a token whose grant has been removed", func(t *testing.T) {
		token := site.token(t, viewer, "read")

		require.NoError(t, site.factory.OAuthUserToken().DeleteMany(session, exp.Equal("userId", viewer.UserID), "Revoked by a test"))

		_, err := v1("/api/v1/suggestions", token)
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
	})

	t.Run("v1 refuses an unknown host", func(t *testing.T) {
		request := site.request(http.MethodGet, "/api/v1/suggestions", site.token(t, viewer, "read"))
		request.Host = "unknown.example"

		err := GetSuggestions_V1(site.server)(echo.New().NewContext(request, httptest.NewRecorder()))
		m1RequireFailure(t, err, "Authorizing request")
		m1RequireFailure(t, err, "Unrecognized Domain")
	})

	t.Run("v1 fails when the User behind the token is gone", func(t *testing.T) {
		ghost := site.user(t, "ghost")
		token := site.token(t, ghost, "read")
		require.NoError(t, session.Collection("User").HardDelete(exp.Equal("_id", ghost.UserID)))

		_, err := v1("/api/v1/suggestions", token)
		m1RequireFailure(t, err, "Finding suggestions")
	})
}

// m1Usernames returns the usernames in a JSON list of accounts, as a JSON list of strings
func m1Usernames(t *testing.T, body []byte) string {

	t.Helper()

	accounts := []object.Account{}
	require.NoError(t, json.Unmarshal(body, &accounts))

	names := make([]string, len(accounts))

	for index, account := range accounts {
		names[index] = account.Username
	}

	result, err := json.Marshal(names)
	require.NoError(t, err)

	return string(result)
}

// FuzzSuggestionsLimit confirms every limit lands inside Mastodon's range
func FuzzSuggestionsLimit(f *testing.F) {

	for _, seed := range []int{0, -1, 1, 40, 80, 81, math.MaxInt, math.MinInt} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, limit int) {
		result := suggestionsLimit(limit)
		require.GreaterOrEqual(t, result, 1)
		require.LessOrEqual(t, result, suggestionsMax)
	})
}

// FuzzSortSuggestions confirms any picks end up most-followed first, newest post breaking ties
func FuzzSortSuggestions(f *testing.F) {

	f.Add([]byte{3, 1, 3, 9, 0, 0, 255, 2})
	f.Add([]byte{})
	f.Add([]byte{7})

	f.Fuzz(func(t *testing.T, data []byte) {

		picks := []suggestionPick{}

		for index := 0; index+1 < len(data); index += 2 {
			picks = append(picks, suggestionPick{user: model.User{FollowerCount: int(data[index])}, newest: int64(data[index+1])})
		}

		sortSuggestions(picks)

		for index := 1; index < len(picks); index++ {
			previous, current := picks[index-1], picks[index]
			require.GreaterOrEqual(t, previous.user.FollowerCount, current.user.FollowerCount)

			if previous.user.FollowerCount == current.user.FollowerCount {
				require.GreaterOrEqual(t, previous.newest, current.newest)
			}
		}
	})
}

// FuzzHasReadScope confirms only the two read scopes, spelled exactly, grant access
func FuzzHasReadScope(f *testing.F) {

	for _, seed := range []string{"read", "read:accounts", "write read", "READ", "read:statuses", "", "reader", " read "} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, scope string) {

		scopes := strings.Split(scope, " ")
		expected := false

		for _, item := range scopes {
			if item == "read" || item == "read:accounts" {
				expected = true
			}
		}

		require.Equal(t, expected, hasReadScope(scopes))
	})
}
