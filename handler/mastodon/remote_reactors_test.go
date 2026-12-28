package mastodon

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// reactorJSON is a Mastodon-style list of accounts, with one on this server, one without a usable profile, and unsafe values.
const reactorJSON = `[
	{"id":"110088","username":"Gina","acct":"Gina","display_name":"Gina <b>G</b>","url":"https://fosstodon.org/@Gina","avatar":"https://cdn.example.com/g.png","header":"javascript:alert(1)","note":"<p>hi</p><script>x</script>","created_at":"2019-03-26T00:00:00.000Z"},
	{"id":"2","username":"ElyseMGrasso","acct":"ElyseMGrasso@wandering.shop","display_name":"Elyse","url":"https://wandering.shop/@ElyseMGrasso"},
	{"id":"3","username":"mine","acct":"mine@my.example","display_name":"Mine","url":"https://my.example/@abc"},
	{"id":"4","username":"nourl","acct":"nourl","display_name":"No URL","url":"javascript:alert(1)"}
]`

// TestFetchRemoteReactors_ReadsAndRebuildsTheOtherServersList serves a Mastodon-style list and checks each
// account is rebuilt in this server's terms, and that accounts which cannot be used are dropped.
func TestFetchRemoteReactors_ReadsAndRebuildsTheOtherServersList(t *testing.T) {

	var requested string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(reactorJSON))
	}))
	defer server.Close()

	host := strings.TrimPrefix(server.URL, "http://")
	accounts := fetchRemoteReactorsLive(server.URL+"/users/davep/statuses/116811463127343333", "my.example", "favourited_by", 40, true)

	require.Equal(t, "/api/v1/statuses/116811463127343333/favourited_by?limit=40", requested)
	require.Len(t, accounts, 2, "an account that lives here, and one with no usable profile, are left out")

	gina := accounts[0]
	require.Equal(t, "Gina@"+host, gina.Acct, "an account on the post's own server gets that server's domain")
	require.Equal(t, model.EncodeRemoteAccountID("https://fosstodon.org/@Gina"), gina.ID)
	require.Equal(t, "Gina G", gina.DisplayName, "markup is stripped from names")
	require.Equal(t, "https://cdn.example.com/g.png", gina.Avatar)
	require.Equal(t, "", gina.Header, "an address that is not a web address is dropped")
	require.NotContains(t, gina.Note, "<script")

	require.Equal(t, "ElyseMGrasso@wandering.shop", accounts[1].Acct, "a full handle is kept as it is")
}

// TestFetchRemoteReactors_YieldsNothingWhenTheServerCannotHelp covers an error response, a post on this server, and a bad address.
func TestFetchRemoteReactors_YieldsNothingWhenTheServerCannotHelp(t *testing.T) {

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	defer server.Close()

	require.Empty(t, fetchRemoteReactorsLive(server.URL+"/users/x/statuses/1", "my.example", "favourited_by", 40, true))

	host := strings.TrimPrefix(server.URL, "http://")
	require.Empty(t, fetchRemoteReactorsLive(server.URL+"/users/x/statuses/1", host, "favourited_by", 40, true), "a post on this server is never asked about")
	require.Empty(t, fetchRemoteReactorsLive("not a url", "my.example", "favourited_by", 40, true))
}

// TestMergeReactors_SkipsAnyoneListedTwice confirms the same person is not shown twice, ignoring case.
func TestMergeReactors_SkipsAnyoneListedTwice(t *testing.T) {

	known := []object.Account{{Acct: "ben@mastodon.social"}}
	others := []object.Account{{Acct: "Ben@Mastodon.Social"}, {Acct: "gina@fosstodon.org"}, {Acct: "gina@fosstodon.org"}}

	merged := mergeReactors(known, others)

	require.Len(t, merged, 2)
	require.Equal(t, "gina@fosstodon.org", merged[1].Acct)
}

// TestFetchRemoteReactors_ReusesRecentAnswers confirms a post's server is asked once per window, per domain
func TestFetchRemoteReactors_ReusesRecentAnswers(t *testing.T) {

	requests := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(reactorJSON))
	}))
	defer server.Close()

	postURL := server.URL + "/users/davep/statuses/116811463127343333"

	first := fetchRemoteReactors(postURL, "my.example", "favourited_by", 40, true)
	second := fetchRemoteReactors(postURL, "my.example", "favourited_by", 40, true)

	require.Equal(t, 1, requests, "the second open reuses the first answer")
	require.Equal(t, first, second)

	fetchRemoteReactors(postURL, "my.example", "reblogged_by", 40, true)
	fetchRemoteReactors(postURL, "other.example", "favourited_by", 40, true)
	require.Equal(t, 3, requests, "another list, or another domain, asks again")
}

// TestReactorMemo_Expires confirms an answer is forgotten once its window passes
func TestReactorMemo_Expires(t *testing.T) {

	memo := newReactorMemo(time.Millisecond)
	memo.set("key", []object.Account{{Acct: "a@b.example"}})

	time.Sleep(5 * time.Millisecond)

	_, found := memo.get("key")
	require.False(t, found)
}

// TestFetchRemoteReactorsLive_AsksNothingForAnUnusablePost covers post addresses that are refused before any request
func TestFetchRemoteReactorsLive_AsksNothingForAnUnusablePost(t *testing.T) {

	requests := 0

	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		requests++
	}))
	defer server.Close()

	check := func(name string, postURL string, ownHost string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Nil(t, fetchRemoteReactorsLive(postURL, ownHost, "favourited_by", 40, true))
		})
	}

	check("an empty address", "", "my.example")
	check("an address with no host", "/users/x/statuses/1", "my.example")
	check("an address that does not parse", "http://[::1", "my.example")
	check("an address with no path", server.URL, "my.example")
	check("an address whose path is only a slash", server.URL+"/", "my.example")
	check("an address whose path is only slashes", server.URL+"///", "my.example")
	check("a post on this server in another case", strings.ToUpper(server.URL)+"/statuses/1", strings.TrimPrefix(server.URL, "http://"))

	require.Zero(t, requests)
}

// TestFetchRemoteReactorsLive_Requests covers what is sent, and answers that cannot be read
func TestFetchRemoteReactorsLive_Requests(t *testing.T) {

	answer := ""
	requested := ""
	accept := ""

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = r.URL.RequestURI()
		accept = r.Header.Get("Accept")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()

	t.Run("the last part of the path is the ID, escaped, and a trailing slash is ignored", func(t *testing.T) {
		answer = `[]`
		accounts := fetchRemoteReactorsLive(server.URL+"/notes/a%20b%3Fc/", "my.example", "reblogged_by", -3, true)
		require.Equal(t, "/api/v1/statuses/a%20b%3Fc/reblogged_by?limit=-3", requested)
		require.Equal(t, "application/json", accept)
		require.NotNil(t, accounts, "an empty answer is an empty list, which the cache can tell from a failure")
		require.Empty(t, accounts)
	})

	t.Run("an answer that is not a list", func(t *testing.T) {
		answer = `{"error":"nope"}`
		require.Nil(t, fetchRemoteReactorsLive(server.URL+"/statuses/1", "my.example", "favourited_by", 40, true))
	})

	t.Run("an answer that is not JSON", func(t *testing.T) {
		answer = `<html>`
		require.Nil(t, fetchRemoteReactorsLive(server.URL+"/statuses/1", "my.example", "favourited_by", 40, true))
	})

	t.Run("an answer larger than the limit", func(t *testing.T) {
		answer = `[{"note":"` + strings.Repeat("x", remoteReactorMaxResponse) + `"}]`
		require.Nil(t, fetchRemoteReactorsLive(server.URL+"/statuses/1", "my.example", "favourited_by", 40, true))
	})

	t.Run("a private address is refused unless the domain allows them", func(t *testing.T) {
		answer = `[]`
		requested = ""
		require.Nil(t, fetchRemoteReactorsLive(server.URL+"/statuses/1", "my.example", "favourited_by", 40, false))
		require.Equal(t, "", requested, "the request never leaves")
	})
}

// TestRemoteReactorAccount confirms which accounts are kept and how each field is rebuilt
func TestRemoteReactorAccount(t *testing.T) {

	checkRefused := func(name string, profileURL string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			account, ok := remoteReactorAccount(object.Account{URL: profileURL, Acct: "x"}, "origin.test", "my.example")
			require.False(t, ok)
			require.Equal(t, object.Account{}, account)
		})
	}

	checkRefused("no profile", "")
	checkRefused("a profile that does not parse", "http://[::1")
	checkRefused("a profile with another scheme", "ftp://other.test/@x")
	checkRefused("a script", "javascript:alert(1)")
	checkRefused("a profile with no host", "https:///@x")
	checkRefused("a relative profile", "/@x")
	checkRefused("a profile on this server", "https://my.example/@x")
	checkRefused("a profile on this server, in capitals with a port", "https://MY.EXAMPLE:8443/@x")

	t.Run("every field of a kept account", func(t *testing.T) {

		account, ok := remoteReactorAccount(object.Account{
			ID:             "their-id",
			Username:       "ada",
			Acct:           "ada",
			DisplayName:    "<i>Ada</i>",
			URL:            "http://other.test/@ada",
			Note:           `<p onclick="x()">hi</p>`,
			Avatar:         "http://cdn.test/a.png",
			AvatarStatic:   "http://cdn.test/ignored.png",
			Header:         "https://cdn.test/h.png",
			HeaderStatic:   "https://cdn.test/ignored.png",
			Bot:            true,
			Group:          true,
			Locked:         true,
			CreatedAt:      "2019-03-26T00:00:00.000Z",
			FollowersCount: 1,
			FollowingCount: 2,
			StatusesCount:  3,
			Fields:         []object.AccountField{{Name: "dropped", Value: "dropped"}},
		}, "origin.test", "my.example")

		require.True(t, ok)
		require.Equal(t, object.Account{
			ID:             model.EncodeRemoteAccountID("http://other.test/@ada"),
			Username:       "ada",
			Acct:           "ada@origin.test",
			DisplayName:    "Ada",
			URL:            "http://other.test/@ada",
			Note:           "<p>hi</p>",
			Avatar:         "http://cdn.test/a.png",
			AvatarStatic:   "http://cdn.test/a.png",
			Header:         "https://cdn.test/h.png",
			HeaderStatic:   "https://cdn.test/h.png",
			Bot:            true,
			Group:          true,
			Locked:         true,
			CreatedAt:      "2019-03-26T00:00:00.000Z",
			FollowersCount: 1,
			FollowingCount: 2,
			StatusesCount:  3,
		}, account)
	})

	t.Run("an empty handle becomes only the origin", func(t *testing.T) {
		// This looks wrong: the handle is "@origin.test", which names nobody
		account, ok := remoteReactorAccount(object.Account{URL: "https://other.test/@x"}, "origin.test", "my.example")
		require.True(t, ok)
		require.Equal(t, "@origin.test", account.Acct)
	})

	t.Run("the origin is added even when the profile lives on a third server", func(t *testing.T) {
		account, ok := remoteReactorAccount(object.Account{URL: "https://third.test/@x", Acct: "x"}, "origin.test", "my.example")
		require.True(t, ok)
		require.Equal(t, "x@origin.test", account.Acct)
	})
}

// TestWebURLOrEmpty confirms only an http or https address with a host is kept, unchanged
func TestWebURLOrEmpty(t *testing.T) {

	for _, kept := range []string{"https://a.test/x.png", "http://a.test", "https://a.test:8080/?q=1#f", "https://user:pw@a.test/"} {
		require.Equal(t, kept, webURLOrEmpty(kept))
	}

	for _, dropped := range []string{"", "a.test/x.png", "//a.test/x.png", "ftp://a.test/x", "javascript:alert(1)", "data:image/png;base64,AAAA", "https://", "https:///x", "http://[::1", "HTTPS ://a.test", "\x00"} {
		require.Equal(t, "", webURLOrEmpty(dropped), "%q", dropped)
	}

	// The scheme is matched after parsing, which lowercases it
	require.Equal(t, "HTTPS://A.TEST/x", webURLOrEmpty("HTTPS://A.TEST/x"))
}

// TestSameDomain_Edges confirms hosts are compared without their case or port
func TestSameDomain_Edges(t *testing.T) {

	require.True(t, sameDomain("example.com", "example.com"))
	require.True(t, sameDomain("EXAMPLE.com:443", "example.COM"))
	require.True(t, sameDomain("example.com:1", "example.com:2"))
	require.True(t, sameDomain("", ""))
	require.True(t, sameDomain(":80", ""))
	require.False(t, sameDomain("example.com", "www.example.com"))
	require.False(t, sameDomain("example.com", "example.org"))
	require.False(t, sameDomain("example.com", ""))

	// This looks wrong: an IPv6 host is cut at its first colon, so any two of them are the same domain
	require.True(t, sameDomain("[2001:db8::1]:443", "[2001:db8::2]:443"))
}

// TestReactorMemo confirms what a full memory forgets, and that an answer is kept until it expires
func TestReactorMemo(t *testing.T) {

	// fill returns a memory with the most answers it may contain, all expiring at the given time
	fill := func(expires time.Time) *reactorMemo {
		memo := newReactorMemo(time.Minute)
		for index := range remoteReactorCacheLimit {
			memo.items["old "+strconv.Itoa(index)] = reactorMemoItem{expires: expires}
		}
		return memo
	}

	t.Run("an answer that was never set", func(t *testing.T) {
		accounts, found := newReactorMemo(time.Minute).get("missing")
		require.False(t, found)
		require.Nil(t, accounts)
	})

	t.Run("an empty answer is remembered as found", func(t *testing.T) {
		memo := newReactorMemo(time.Minute)
		memo.set("key", nil)
		accounts, found := memo.get("key")
		require.True(t, found)
		require.Nil(t, accounts)
	})

	t.Run("setting a key again replaces its answer", func(t *testing.T) {
		memo := newReactorMemo(time.Minute)
		memo.set("key", []object.Account{{Acct: "first"}})
		memo.set("key", []object.Account{{Acct: "second"}})
		accounts, found := memo.get("key")
		require.True(t, found)
		require.Equal(t, []object.Account{{Acct: "second"}}, accounts)
		require.Len(t, memo.items, 1)
	})

	t.Run("a full memory drops only its expired answers", func(t *testing.T) {
		memo := fill(time.Now().Add(-time.Second))
		memo.items["old 0"] = reactorMemoItem{expires: time.Now().Add(time.Hour)}
		memo.set("new", []object.Account{{Acct: "a"}})
		require.Len(t, memo.items, 2)
		require.Contains(t, memo.items, "old 0")
		require.Contains(t, memo.items, "new")
	})

	t.Run("a full memory with nothing expired starts over", func(t *testing.T) {
		memo := fill(time.Now().Add(time.Hour))
		memo.set("new", []object.Account{{Acct: "a"}})
		require.Len(t, memo.items, 1)
		require.Contains(t, memo.items, "new")
	})

	t.Run("a memory one short of full keeps everything", func(t *testing.T) {
		memo := fill(time.Now().Add(-time.Second))
		delete(memo.items, "old 0")
		memo.set("new", nil)
		require.Len(t, memo.items, remoteReactorCacheLimit)
	})

	t.Run("a window of zero forgets at once", func(t *testing.T) {
		memo := newReactorMemo(-time.Second)
		memo.set("key", []object.Account{{Acct: "a"}})
		_, found := memo.get("key")
		require.False(t, found)
	})

	t.Run("readers and writers at the same time", func(t *testing.T) {
		memo := newReactorMemo(time.Minute)
		var waitGroup sync.WaitGroup

		for worker := range 8 {
			waitGroup.Add(1)
			go func() {
				defer waitGroup.Done()
				for index := range 300 {
					key := strconv.Itoa(worker) + " " + strconv.Itoa(index)
					memo.set(key, nil)
					memo.get(key)
				}
			}()
		}

		waitGroup.Wait()
		require.LessOrEqual(t, len(memo.items), remoteReactorCacheLimit)
	})
}

// FuzzRemoteReactorAccount asserts a kept account is on another server and has only web addresses
func FuzzRemoteReactorAccount(f *testing.F) {

	f.Add("https://fosstodon.org/@Gina", "Gina", "https://cdn.example.com/g.png", "javascript:alert(1)", "Gina <b>G</b>", "<p>hi</p><script>x</script>", "fosstodon.org", "my.example")
	f.Add("https://my.example/@abc", "mine@my.example", "", "", "", "", "o.test", "MY.EXAMPLE:443")
	f.Add("http://[::1", "", "\xff", "\xff", "\xff", "\xff", "", "")
	f.Add("https:///@x", "@", "//a", "data:x", "", "", ":", ":")

	f.Fuzz(func(t *testing.T, profileURL string, acct string, avatar string, header string, displayName string, note string, originHost string, ownHost string) {

		account, ok := remoteReactorAccount(object.Account{URL: profileURL, Acct: acct, Avatar: avatar, Header: header, DisplayName: displayName, Note: note}, originHost, ownHost)

		if !ok {
			require.Equal(t, object.Account{}, account)
			return
		}

		require.Equal(t, profileURL, account.URL)
		require.Equal(t, profileURL, webURLOrEmpty(profileURL))
		require.Contains(t, account.Acct, "@")
		require.Contains(t, []string{"", avatar}, account.Avatar)
		require.Contains(t, []string{"", header}, account.Header)
		require.Equal(t, account.Avatar, account.AvatarStatic)
		require.Equal(t, account.Header, account.HeaderStatic)

		postURL, decoded := model.DecodeRemoteAccountID(account.ID)
		require.True(t, decoded)
		require.Equal(t, profileURL, postURL)
	})
}

// FuzzWebURLOrEmpty asserts the answer is the address itself or nothing, and never changes when asked twice
func FuzzWebURLOrEmpty(f *testing.F) {

	f.Add("https://a.test/x.png")
	f.Add("javascript:alert(1)")
	f.Add("http://[::1")
	f.Add("")
	f.Add("\xff\x00")

	f.Fuzz(func(t *testing.T, address string) {

		result := webURLOrEmpty(address)

		require.Contains(t, []string{"", address}, result)
		require.Equal(t, result, webURLOrEmpty(result))

		if result != "" {
			lower := strings.ToLower(result)
			require.True(t, strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"))
		}
	})
}

// isASCII reports whether a string has only ASCII bytes
func isASCII(value string) bool {
	return strings.IndexFunc(value, func(r rune) bool { return r >= utf8.RuneSelf }) == -1
}

// FuzzSameDomain asserts the comparison is reflexive and symmetric, and ignores case
func FuzzSameDomain(f *testing.F) {

	f.Add("example.com", "EXAMPLE.com:443")
	f.Add("", ":80")
	f.Add("[::1]:80", "[::2]")
	f.Add("\xff", "\xfe")

	f.Fuzz(func(t *testing.T, left string, right string) {
		require.True(t, sameDomain(left, left))
		require.Equal(t, sameDomain(left, right), sameDomain(right, left))

		// ASCII capitals never change the answer
		if isASCII(left) {
			require.True(t, sameDomain(left, strings.ToUpper(left)))
		}
	})
}
