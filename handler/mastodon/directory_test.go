package mastodon

import (
	"fmt"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
)

// m2Usernames lists the usernames of accounts, in order
func m2Usernames(accounts []object.Account) []string {

	result := make([]string, 0, len(accounts))

	for _, account := range accounts {
		result = append(result, account.Username)
	}

	return result
}

// TestGetDirectory_UnknownHostAndDatabaseFailure covers a host that is not served, and a lost database
func TestGetDirectory_UnknownHostAndDatabaseFailure(t *testing.T) {

	live := m2NewDisconnectedLive(t)

	t.Run("a host this server does not serve is a 421", func(t *testing.T) {
		accounts, pageInfo, err := GetDirectory(live.server)(m2User(), txn.GetDirectory{Host: "not-served.example"})
		require.Nil(t, accounts)
		require.Equal(t, toot.PageInfo{}, pageInfo)
		require.Equal(t, http.StatusMisdirectedRequest, derp.ErrorCode(err))
		require.Equal(t, "Unrecognized Domain", derp.Message(err))
	})

	t.Run("a lost database is an error, not an empty directory", func(t *testing.T) {
		accounts, _, err := GetDirectory(live.server)(m2User(), txn.GetDirectory{Host: live.host})
		require.Nil(t, accounts)
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Querying users", derp.Message(err))
	})
}

// TestGetDirectory_EmptyDomain confirms a domain with no public Users has an empty directory, not a nil one
func TestGetDirectory_EmptyDomain(t *testing.T) {

	live := m2NewLive(t)
	live.m2SaveUser(t, "hidden", false, 1000, 1000)

	accounts, pageInfo, err := GetDirectory(live.server)(m2User(), txn.GetDirectory{Host: live.host})

	require.NoError(t, err)
	require.Equal(t, []object.Account{}, accounts)
	require.Equal(t, toot.PageInfo{}, pageInfo)
}

// TestGetDirectory_Live lists a real domain's public Users in each order, with each kind of paging
func TestGetDirectory_Live(t *testing.T) {

	live := m2NewLive(t)

	// Three public Users, created in one order and updated in another, and one that is not public
	old := live.m2SaveUser(t, "old", true, 1000, 9000)
	live.m2SaveUser(t, "middle", true, 2000, 7000)
	live.m2SaveUser(t, "new", true, 3000, 8000)
	live.m2SaveUser(t, "hidden", false, 4000, 9999)

	// list runs the handler and returns the usernames it answers with
	list := func(t *testing.T, auth model.Authorization, transaction txn.GetDirectory) []string {
		t.Helper()
		transaction.Host = live.host
		accounts, pageInfo, err := GetDirectory(live.server)(auth, transaction)
		require.NoError(t, err)
		require.Equal(t, toot.PageInfo{}, pageInfo, "the directory never sends paging links")
		return m2Usernames(accounts)
	}

	check := func(name string, transaction txn.GetDirectory, want ...string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, append([]string{}, want...), list(t, m2User(), transaction))
		})
	}

	check("the default order is most recently updated first, without the User who is not public", txn.GetDirectory{}, "old", "new", "middle")
	check("order=new is newest account first", txn.GetDirectory{Order: "new"}, "new", "middle", "old")
	check("order=active is the default order", txn.GetDirectory{Order: "active"}, "old", "new", "middle")
	check("an unknown order is the default order", txn.GetDirectory{Order: "NEW"}, "old", "new", "middle")
	check("a limit cuts the list", txn.GetDirectory{Limit: 2}, "old", "new")
	check("an offset skips into the list", txn.GetDirectory{Offset: 1}, "new", "middle")
	check("limit and offset together make a page", txn.GetDirectory{Limit: 1, Offset: 1}, "new")
	check("the last page may be short", txn.GetDirectory{Limit: 2, Offset: 2}, "middle")
	check("an offset at the end yields nothing", txn.GetDirectory{Offset: 3})
	check("an offset far past the end yields nothing", txn.GetDirectory{Offset: 1 << 30})

	// Offset plus limit wraps to a negative row limit here, and the answer is still an empty page
	check("the largest offset yields nothing", txn.GetDirectory{Offset: math.MaxInt})
	check("a negative offset is zero", txn.GetDirectory{Offset: -5}, "old", "new", "middle")
	check("a limit of zero is the default", txn.GetDirectory{Limit: 0}, "old", "new", "middle")
	check("a negative limit is the default", txn.GetDirectory{Limit: -1}, "old", "new", "middle")
	check("remote accounts are not listed, whatever local says", txn.GetDirectory{Local: false}, "old", "new", "middle")

	t.Run("an anonymous caller sees the same directory", func(t *testing.T) {
		require.Equal(t, []string{"old", "new", "middle"}, list(t, model.Authorization{}, txn.GetDirectory{}))
	})

	t.Run("each account includes the User's public details and visible post count", func(t *testing.T) {

		publishDate := time.Date(2026, 9, 18, 9, 0, 0, 0, time.UTC).Unix()
		post := live.m2Post(t, publishDate, "cats")
		post.AttributedTo.UserID = old.UserID
		live.m2Save(t, "Stream", &post)

		accounts, _, err := GetDirectory(live.server)(m2User(), txn.GetDirectory{Host: live.host, Limit: 1})
		require.NoError(t, err)
		require.Len(t, accounts, 1)

		account := accounts[0]
		require.Equal(t, old.UserID.Hex(), account.ID)
		require.Equal(t, "old", account.Acct)
		require.Equal(t, "User old", account.DisplayName)
		require.True(t, account.Discoverable)
		require.Equal(t, 1, account.StatusesCount)
		require.Equal(t, "2026-09-18", account.LastStatusAt)
		require.Equal(t, "1970-01-01T00:00:01.000Z", account.CreatedAt)
	})
}

// TestGetDirectory_LimitBounds confirms the default page is 40 accounts and the largest is 80
func TestGetDirectory_LimitBounds(t *testing.T) {

	live := m2NewLive(t)

	for index := range directoryMaxLimit + 5 {
		live.m2SaveUser(t, fmt.Sprintf("user%03d", index), true, int64(index), int64(index))
	}

	check := func(name string, transaction txn.GetDirectory, wantCount int, wantFirst string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			transaction.Host = live.host
			accounts, _, err := GetDirectory(live.server)(m2User(), transaction)
			require.NoError(t, err)
			require.Len(t, accounts, wantCount)
			require.Equal(t, wantFirst, accounts[0].Username)
		})
	}

	check("no limit yields forty", txn.GetDirectory{}, directoryDefaultLimit, "user084")
	check("a limit of eighty is honoured", txn.GetDirectory{Limit: 80}, 80, "user084")
	check("a limit over eighty is cut to eighty", txn.GetDirectory{Limit: 5000}, directoryMaxLimit, "user084")
	check("the largest int as a limit is cut to eighty", txn.GetDirectory{Limit: int(^uint(0) >> 1)}, directoryMaxLimit, "user084")
	check("the second default page starts at the forty-first account", txn.GetDirectory{Offset: 40}, 40, "user044")
	check("a page that reaches the end is short", txn.GetDirectory{Offset: 80, Limit: 80}, 5, "user004")
}
