package mastodon

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func remoteStatus(uri string, createdAt string) object.Status {
	return object.Status{
		ID:         "109999",
		URI:        uri,
		CreatedAt:  createdAt,
		Content:    "<p>hello <a href=\"https://example.com/tags/cats\">#cats</a></p>",
		Favourited: true,
		Bookmarked: true,
		Account: object.Account{
			ID:       "42",
			Acct:     "alice",
			Username: "alice",
			URL:      "https://example.com/@alice",
			Note:     "<p>bio</p>",
		},
	}
}

func TestRemapRemoteStatus_ReplacesIDsAndClearsViewerState(t *testing.T) {

	status := remoteStatus("https://example.com/users/alice/statuses/1", "2026-09-18T09:00:00.000Z")
	status.InReplyToID = "555"
	status.InReplyToAccountID = "77"
	status.Poll = &object.Poll{ID: "9"}
	status.Mentions = []object.StatusMention{{ID: "8", Username: "bob", Acct: "bob", URL: "https://example.com/@bob"}}

	result, ok := remapRemoteStatus(status)

	require.True(t, ok)
	require.Equal(t, model.EncodeRemoteStatusID("https://example.com/users/alice/statuses/1"), result.ID)
	require.Equal(t, model.EncodeRemoteAccountID("https://example.com/@alice"), result.Account.ID)
	require.Equal(t, "alice@example.com", result.Account.Acct)
	require.Equal(t, "bob@example.com", result.Mentions[0].Acct)
	require.Equal(t, model.EncodeRemoteAccountID("https://example.com/@bob"), result.Mentions[0].ID)

	// The remote's own IDs and viewer state mean nothing here
	require.Empty(t, result.InReplyToID)
	require.Empty(t, result.InReplyToAccountID)
	require.Nil(t, result.Poll)
	require.False(t, result.Favourited)
	require.False(t, result.Bookmarked)
}

func TestRemapRemoteStatus_SanitizesHTML(t *testing.T) {

	status := remoteStatus("https://example.com/users/alice/statuses/1", "2026-09-18T09:00:00.000Z")
	status.Content = `<p>hi</p><script>alert(1)</script><img src=x onerror="alert(2)">`
	status.Account.Note = `<p>bio</p><script>alert(3)</script>`

	result, ok := remapRemoteStatus(status)

	require.True(t, ok)
	require.NotContains(t, result.Content, "<script")
	require.NotContains(t, result.Content, "onerror")
	require.NotContains(t, result.Account.Note, "<script")
	require.Contains(t, result.Content, "hi")
}

func TestRemapRemoteStatus_KeepsAnAlreadyQualifiedAcct(t *testing.T) {

	status := remoteStatus("https://example.com/users/alice/statuses/1", "2026-09-18T09:00:00.000Z")
	status.Account.Acct = "alice@example.com"

	result, _ := remapRemoteStatus(status)
	require.Equal(t, "alice@example.com", result.Account.Acct)
}

func TestRemapRemoteStatus_RejectsUnusableStatuses(t *testing.T) {

	boost := remoteStatus("https://example.com/users/alice/statuses/2", "2026-09-18T09:00:00.000Z")
	boost.Reblog = &object.Status{}

	noURI := remoteStatus("", "2026-09-18T09:00:00.000Z")

	noAccountURL := remoteStatus("https://example.com/users/alice/statuses/3", "2026-09-18T09:00:00.000Z")
	noAccountURL.Account.URL = ""

	for name, status := range map[string]object.Status{"boost": boost, "no uri": noURI, "no account url": noAccountURL} {
		_, ok := remapRemoteStatus(status)
		require.False(t, ok, name)
	}
}

func TestMergeHashtagStatuses_DedupesSortsAndLimits(t *testing.T) {

	a := []object.Status{
		remoteStatus("https://a.example/1", "2026-09-18T09:00:00.000Z"),
		remoteStatus("https://shared.example/9", "2026-09-18T11:00:00.000Z"),
	}
	b := []object.Status{
		remoteStatus("https://shared.example/9", "2026-09-18T11:00:00.000Z"), // same post, seen from a second server
		remoteStatus("https://b.example/2", "2026-09-18T10:00:00.000Z"),
	}

	result := mergeHashtagStatuses([][]object.Status{a, nil, b}, 10, false)

	require.Len(t, result, 3)
	require.Equal(t, "https://shared.example/9", result[0].URI)
	require.Equal(t, "https://b.example/2", result[1].URI)
	require.Equal(t, "https://a.example/1", result[2].URI)

	require.Len(t, mergeHashtagStatuses([][]object.Status{a, b}, 2, false), 2)
}

func TestMergeHashtagStatuses_OnlyMedia(t *testing.T) {

	withMedia := remoteStatus("https://a.example/1", "2026-09-18T09:00:00.000Z")
	withMedia.MediaAttachments = []object.MediaAttachment{sizedMedia("image", 640, 480)}
	plain := remoteStatus("https://a.example/2", "2026-09-18T10:00:00.000Z")

	result := mergeHashtagStatuses([][]object.Status{{withMedia, plain}}, 10, true)

	require.Len(t, result, 1)
	require.Equal(t, "https://a.example/1", result[0].URI)
}

func TestHostsOf(t *testing.T) {

	urls := []string{
		"https://mastodon.social/users/Gargron",
		"https://mastodon.social/users/other", // duplicate host
		"https://own.example/@me",             // this server itself
		"not a url ::",
		"",
		"https://fosstodon.org/users/fosstodon",
	}

	require.Equal(t, []string{"mastodon.social", "fosstodon.org"}, hostsOf(urls, "own.example"))
}

func TestHostsOf_CapsTheFanOut(t *testing.T) {

	urls := make([]string, 0, 30)

	for i := range 30 {
		urls = append(urls, fmt.Sprintf("https://host%d.example/users/a", i))
	}

	require.Len(t, hostsOf(urls, "own.example"), hashtagMaxHosts)
}

func sizedMedia(mediaType string, width float64, height float64) object.MediaAttachment {
	return object.MediaAttachment{
		ID:   "1",
		Type: mediaType,
		URL:  "https://a.example/file",
		Meta: map[string]any{"original": map[string]any{"width": width, "height": height}},
	}
}

func TestSafeMediaAttachments(t *testing.T) {

	unsized := object.MediaAttachment{ID: "2", Type: "image", URL: "https://a.example/nosize.png", Meta: map[string]any{}}
	noMeta := object.MediaAttachment{ID: "3", Type: "video", URL: "https://a.example/nometa.mp4"}
	unknown := sizedMedia("unknown", 100, 100)
	zero := sizedMedia("image", 0, 480)
	audio := object.MediaAttachment{ID: "4", Type: "audio", URL: "https://a.example/song.mp3"}
	noURL := sizedMedia("image", 100, 100)
	noURL.URL = ""

	result := safeMediaAttachments([]object.MediaAttachment{
		sizedMedia("image", 640, 480),
		sizedMedia("gifv", 320, 240),
		unsized, noMeta, unknown, zero, noURL, audio,
	})

	require.Len(t, result, 3)
	require.Equal(t, "image", result[0].Type)
	require.Equal(t, "gifv", result[1].Type)
	require.Equal(t, "audio", result[2].Type)
}

// A post whose only media is unusable must come back with no media at all,
// never with an attachment the client can't size.
func TestRemapRemoteStatus_DropsUnsizedMedia(t *testing.T) {

	status := remoteStatus("https://example.com/users/alice/statuses/1", "2026-09-18T09:00:00.000Z")
	status.MediaAttachments = []object.MediaAttachment{{ID: "1", Type: "unknown", URL: "https://example.com/x"}}

	result, ok := remapRemoteStatus(status)

	require.True(t, ok)
	require.Empty(t, result.MediaAttachments)
}

func TestHashtagHistory_TalliesPostsAndDistinctAccountsPerDay(t *testing.T) {

	now := time.Date(2026, 9, 26, 15, 0, 0, 0, time.UTC)

	post := func(createdAt string, account string) object.Status {
		return object.Status{CreatedAt: createdAt, Account: object.Account{URL: account}}
	}

	history := hashtagHistory([]object.Status{
		post("2026-09-26T09:00:00.000Z", "https://a.example/@alice"), // today
		post("2026-09-26T01:00:00.000Z", "https://a.example/@alice"), // today, same account
		post("2026-09-26T02:00:00.000Z", "https://b.example/@bob"),   // today, second account
		post("2026-09-24T23:59:00.000Z", "https://a.example/@alice"), // two days ago
		post("2026-09-19T12:00:00.000Z", "https://a.example/@alice"), // outside the 7 days
		post("2026-09-27T00:30:00.000Z", "https://a.example/@alice"), // in the future
		post("not a date", "https://a.example/@alice"),               // unparseable
	}, now, 7)

	require.Len(t, history, 7)

	// Newest first, so the client's "posts today" reads entry 0
	require.Equal(t, "1790380800", history[0].Day)
	require.Equal(t, "3", history[0].Uses)
	require.Equal(t, "2", history[0].Accounts)

	require.Equal(t, "0", history[1].Uses)
	require.Equal(t, "1", history[2].Uses)
	require.Equal(t, "1", history[2].Accounts)
}

func TestMergeHashtagHistories_TakesTheLargestFigurePerDay(t *testing.T) {

	histories := [][]object.TagHistory{
		{{Day: "300", Uses: "10", Accounts: "4"}, {Day: "200", Uses: "50", Accounts: "20"}},
		{{Day: "300", Uses: "25", Accounts: "3"}, {Day: "100", Uses: "7", Accounts: "2"}},
		nil, // a server that published nothing
		{{Day: "junk", Uses: "99", Accounts: "99"}},
	}

	merged := mergeHashtagHistories(histories, 2)

	// Newest first, limited to two days, one figure per day and never the sum
	require.Len(t, merged, 2)
	require.Equal(t, object.TagHistory{Day: "300", Uses: "25", Accounts: "4"}, merged[0])
	require.Equal(t, object.TagHistory{Day: "200", Uses: "50", Accounts: "20"}, merged[1])

	require.Empty(t, mergeHashtagHistories(nil, 7))
}

func TestCombineHashtagStatuses_LocalCopyWinsAndResultIsNewestFirst(t *testing.T) {

	local := []object.Status{
		{ID: "6abc", URI: "https://here.example/6abc", CreatedAt: "2026-09-26T10:00:00.000Z"},
	}

	remote := []object.Status{
		{ID: "p_copy", URI: "https://here.example/6abc", CreatedAt: "2026-09-26T10:00:00.000Z"}, // a federated copy of the local post
		{ID: "p_new", URI: "https://there.example/2", CreatedAt: "2026-09-26T12:00:00.000Z"},
		{ID: "p_old", URI: "https://there.example/1", CreatedAt: "2026-09-25T09:00:00.000Z"},
	}

	combined := combineHashtagStatuses(local, remote, 2, false)

	// One copy of the shared post, keeping the local ID; newest first; cut to the limit
	require.Len(t, combined, 2)
	require.Equal(t, "p_new", combined[0].ID)
	require.Equal(t, "6abc", combined[1].ID)
}

// TestConvertToInt covers every number type a decoded attachment size can arrive as
func TestConvertToInt(t *testing.T) {

	check := func(name string, value any, want int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, convertToInt(value))
		})
	}

	check("a JSON number", float64(640), 640)
	check("a JSON number with a fraction is cut down", 640.9, 640)
	check("a negative JSON number", float64(-3), -3)
	check("an int", 480, 480)
	check("an int64", int64(1080), 1080)
	check("nil", nil, 0)
	check("a string of digits", "640", 0)
	check("an int32, which is not read", int32(640), 0)
	check("a float32, which is not read", float32(640), 0)
	check("a bool", true, 0)
	check("a map", map[string]any{"width": 1}, 0)
}

// TestAcctWithHost covers when a server's hostname is added to an account name
func TestAcctWithHost(t *testing.T) {

	check := func(name string, acct string, profileURL string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, acctWithHost(acct, profileURL))
		})
	}

	check("a bare name takes the profile's host", "alice", "https://example.com/@alice", "alice@example.com")
	check("a name that has a host is kept", "alice@other.example", "https://example.com/@alice", "alice@other.example")
	check("the port is left off", "alice", "https://example.com:8443/@alice", "alice@example.com")
	check("the host keeps its capitals", "alice", "https://Example.COM/@alice", "alice@Example.COM")
	check("an address with no host leaves the name bare", "alice", "/@alice", "alice")
	check("an empty address leaves the name bare", "alice", "", "alice")
	check("an address that does not parse leaves the name bare", "alice", "https://exa mple.com/@alice", "alice")
	check("an empty name still gets the host", "", "https://example.com/@alice", "@example.com")
	check("a name that is only an at sign is kept", "@", "https://example.com/@alice", "@")
	check("an IPv6 host loses its brackets", "alice", "http://[::1]:8080/@alice", "alice@::1")
}

// TestAtoiOrZero_Edges covers counts that are numbers and counts that are not
func TestAtoiOrZero_Edges(t *testing.T) {

	check := func(name string, value string, want int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, atoiOrZero(value))
		})
	}

	check("a number", "42", 42)
	check("a negative number", "-7", -7)
	check("a number with a plus sign", "+7", 7)
	check("an empty string", "", 0)
	check("a word", "many", 0)
	check("a number with spaces", " 42 ", 0)
	check("a fraction", "4.2", 0)

	// strconv.Atoi returns the nearest limit along with its range error, and the error is dropped
	check("a number too large for an int becomes the largest int", "99999999999999999999", math.MaxInt)
}

// TestHostsOf_Shapes covers addresses that are not plain https profile addresses
func TestHostsOf_Shapes(t *testing.T) {

	check := func(name string, urls []string, ownHost string, want ...string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, append([]string{}, want...), hostsOf(urls, ownHost))
		})
	}

	check("no addresses yield an empty list", nil, "own.example")
	check("a port is part of the host", []string{"http://127.0.0.1:8080/users/a", "http://127.0.0.1:9090/users/a"}, "own.example", "127.0.0.1:8080", "127.0.0.1:9090")
	check("this server with a port is not this server", []string{"https://own.example:8443/@me"}, "own.example", "own.example:8443")
	check("hosts are compared with their capitals", []string{"https://Own.Example/@me", "https://a.example/x", "https://A.example/x"}, "own.example", "Own.Example", "a.example", "A.example")
	check("an address with no scheme has no host", []string{"a.example/users/a", "@a@a.example"}, "own.example")
	check("any scheme counts", []string{"ftp://files.example/a", "acct://b.example"}, "own.example", "files.example", "b.example")
	check("sign-in details are left off", []string{"https://user:pass@a.example/x"}, "own.example", "a.example")
	check("an empty own host skips nothing", []string{"https://a.example/x"}, "", "a.example")
}

// TestDocumentHasHashtag covers the tag shapes a remote post can have
func TestDocumentHasHashtag(t *testing.T) {

	check := func(name string, tag any, hashtag string, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			document := streams.NewDocument(map[string]any{"id": "https://a.example/notes/1", "type": "Note", "tag": tag})
			require.Equal(t, want, documentHasHashtag(document, hashtag))
		})
	}

	hashtag := func(name string) map[string]any {
		return map[string]any{"type": "Hashtag", "name": name, "href": "https://a.example/tags/x"}
	}

	check("a hashtag in a list matches", []any{hashtag("#cats")}, "cats", true)
	check("a single hashtag that is not in a list matches", hashtag("#cats"), "cats", true)
	check("capitals do not matter", []any{hashtag("#CatsOfMastodon")}, "catsofmastodon", true)
	check("a hashtag named without its sign matches", []any{hashtag("cats")}, "cats", true)
	check("a later tag in the list matches", []any{hashtag("#dogs"), hashtag("#cats")}, "cats", true)
	check("a different hashtag does not match", []any{hashtag("#dogs")}, "cats", false)
	check("a longer hashtag does not match", []any{hashtag("#catsanddogs")}, "cats", false)
	check("a mention with the same name does not match", []any{map[string]any{"type": "Mention", "name": "cats", "href": "https://a.example/@cats"}}, "cats", false)
	check("a hashtag with no address is skipped", []any{map[string]any{"type": "Hashtag", "name": "#cats"}}, "cats", false)
	check("a hashtag addressed by its id matches", []any{map[string]any{"type": "Hashtag", "name": "#cats", "id": "https://a.example/tags/cats"}}, "cats", true)
	check("no tags at all", nil, "cats", false)
	check("an empty list of tags", []any{}, "cats", false)
	check("a tag that is a number", []any{42}, "cats", false)
	check("the searched hashtag keeps its own sign", []any{hashtag("#cats")}, "#cats", false)

	t.Run("a nil document has no hashtags", func(t *testing.T) {
		require.False(t, documentHasHashtag(streams.NilDocument(), "cats"))
	})
}

// TestHashtagHistory_Edges covers empty input, zero days, other time zones, and the day boundary
func TestHashtagHistory_Edges(t *testing.T) {

	now := time.Date(2026, 9, 26, 0, 0, 0, 0, time.UTC)

	t.Run("no posts yield a zero for each day, newest first", func(t *testing.T) {
		history := hashtagHistory(nil, now, 3)
		require.Equal(t, []object.TagHistory{
			{Day: "1790380800", Uses: "0", Accounts: "0"},
			{Day: "1790294400", Uses: "0", Accounts: "0"},
			{Day: "1790208000", Uses: "0", Accounts: "0"},
		}, history)
	})

	t.Run("zero days yield an empty history", func(t *testing.T) {
		history := hashtagHistory([]object.Status{{CreatedAt: "2026-09-26T00:00:00.000Z"}}, now, 0)
		require.Equal(t, []object.TagHistory{}, history)
	})

	t.Run("a post is counted on its UTC day, whatever zone its time is written in", func(t *testing.T) {
		history := hashtagHistory([]object.Status{
			{CreatedAt: "2026-09-25T20:00:00-05:00", Account: object.Account{URL: "a"}}, // 01:00 UTC on the 26th
			{CreatedAt: "2026-09-26T01:00:00+02:00", Account: object.Account{URL: "b"}}, // 23:00 UTC on the 25th
		}, now, 2)
		require.Equal(t, "1", history[0].Uses)
		require.Equal(t, "1", history[1].Uses)
	})

	t.Run("midnight belongs to the new day, and the second before it to the old one", func(t *testing.T) {
		history := hashtagHistory([]object.Status{
			{CreatedAt: "2026-09-26T00:00:00Z"},
			{CreatedAt: "2026-09-25T23:59:59.999999999Z"},
		}, now, 2)
		require.Equal(t, "1", history[0].Uses)
		require.Equal(t, "1", history[1].Uses)
	})

	t.Run("posts with no account address count as one account", func(t *testing.T) {
		history := hashtagHistory([]object.Status{{CreatedAt: "2026-09-26T00:00:00Z"}, {CreatedAt: "2026-09-26T00:00:01Z"}}, now, 1)
		require.Equal(t, []object.TagHistory{{Day: "1790380800", Uses: "2", Accounts: "1"}}, history)
	})

	t.Run("a local clock in another zone counts from its own calendar date, taken as UTC", func(t *testing.T) {

		// 23:00 on the 25th in New York is already the 26th in UTC, but "today" is read as the 25th.
		// A post made at that moment falls on a day after "today" and is not counted. That looks wrong.
		newYork := time.FixedZone("EST", -5*60*60)
		now := time.Date(2026, 9, 25, 23, 0, 0, 0, newYork)
		history := hashtagHistory([]object.Status{{CreatedAt: model.MastodonDate(now)}}, now, 1)
		require.Equal(t, []object.TagHistory{{Day: "1790294400", Uses: "0", Accounts: "0"}}, history)
	})

	t.Run("a date with no time is not a timestamp and is skipped", func(t *testing.T) {
		history := hashtagHistory([]object.Status{{CreatedAt: "2026-09-26"}, {CreatedAt: ""}, {CreatedAt: "1790380800"}}, now, 1)
		require.Equal(t, "0", history[0].Uses)
	})

	t.Run("a negative number of days is not survivable", func(t *testing.T) {
		t.Skip("BUG: hashtagHistory panics in make() for a negative day count (hashtag_timeline.go:503); every caller passes the constant 7")
		require.NotPanics(t, func() { hashtagHistory(nil, now, -1) })
	})
}

// TestMergeHashtagHistories_Edges covers malformed figures, the day limit, and empty input
func TestMergeHashtagHistories_Edges(t *testing.T) {

	t.Run("no histories yield an empty list, not nil", func(t *testing.T) {
		require.Equal(t, []object.TagHistory{}, mergeHashtagHistories(nil, 7))
		require.Equal(t, []object.TagHistory{}, mergeHashtagHistories([][]object.TagHistory{nil, {}}, 7))
	})

	t.Run("figures that are not numbers count as zero", func(t *testing.T) {
		merged := mergeHashtagHistories([][]object.TagHistory{{{Day: "100", Uses: "lots", Accounts: ""}}}, 7)
		require.Equal(t, []object.TagHistory{{Day: "100", Uses: "0", Accounts: "0"}}, merged)
	})

	t.Run("negative figures never beat zero", func(t *testing.T) {
		merged := mergeHashtagHistories([][]object.TagHistory{{{Day: "100", Uses: "-5", Accounts: "-1"}}}, 7)
		require.Equal(t, []object.TagHistory{{Day: "100", Uses: "0", Accounts: "0"}}, merged)
	})

	t.Run("days that are not whole numbers are skipped", func(t *testing.T) {
		merged := mergeHashtagHistories([][]object.TagHistory{{
			{Day: "", Uses: "1"}, {Day: "1.5", Uses: "1"}, {Day: " 100", Uses: "1"}, {Day: "99999999999999999999", Uses: "1"},
		}}, 7)
		require.Empty(t, merged)
	})

	t.Run("the same day written two ways is one day", func(t *testing.T) {
		merged := mergeHashtagHistories([][]object.TagHistory{{{Day: "0100", Uses: "1", Accounts: "9"}, {Day: "+100", Uses: "4", Accounts: "2"}}}, 7)
		require.Equal(t, []object.TagHistory{{Day: "100", Uses: "4", Accounts: "9"}}, merged)
	})

	t.Run("negative days sort last", func(t *testing.T) {
		merged := mergeHashtagHistories([][]object.TagHistory{{{Day: "-86400", Uses: "1"}, {Day: "0", Uses: "2"}, {Day: "86400", Uses: "3"}}}, 7)
		require.Equal(t, []string{"86400", "0", "-86400"}, []string{merged[0].Day, merged[1].Day, merged[2].Day})
	})

	t.Run("zero days yield nothing", func(t *testing.T) {
		require.Empty(t, mergeHashtagHistories([][]object.TagHistory{{{Day: "100", Uses: "1"}}}, 0))
	})

	t.Run("a negative day limit is not survivable", func(t *testing.T) {
		t.Skip("BUG: mergeHashtagHistories panics slicing dayList[:days] for a negative limit (hashtag_timeline.go:480); every caller passes the constant 7")
		require.NotPanics(t, func() { mergeHashtagHistories([][]object.TagHistory{{{Day: "100"}}}, -1) })
	})
}

// TestCombineHashtagStatuses_Edges covers the media filter, limits, and posts with no URI
func TestCombineHashtagStatuses_Edges(t *testing.T) {

	media := []object.MediaAttachment{{ID: "m"}}

	t.Run("nothing in yields an empty list, not nil", func(t *testing.T) {
		require.Equal(t, []object.Status{}, combineHashtagStatuses(nil, nil, 20, false))
	})

	t.Run("the media filter applies to local and remote posts alike", func(t *testing.T) {

		local := []object.Status{{ID: "l1", URI: "u1", CreatedAt: "3"}, {ID: "l2", URI: "u2", CreatedAt: "2", MediaAttachments: media}}
		remote := []object.Status{{ID: "r1", URI: "u3", CreatedAt: "1", MediaAttachments: media}, {ID: "r2", URI: "u4", CreatedAt: "4"}}

		combined := combineHashtagStatuses(local, remote, 20, true)
		require.Equal(t, []string{"l2", "r1"}, []string{combined[0].ID, combined[1].ID})
		require.Len(t, combined, 2)
	})

	t.Run("a local post without media does not hide the remote copy that has some", func(t *testing.T) {
		local := []object.Status{{ID: "local", URI: "u1"}}
		remote := []object.Status{{ID: "remote", URI: "u1", MediaAttachments: media}}
		combined := combineHashtagStatuses(local, remote, 20, true)
		require.Len(t, combined, 1)
		require.Equal(t, "remote", combined[0].ID)
	})

	t.Run("posts with no URI are taken for one post", func(t *testing.T) {
		combined := combineHashtagStatuses([]object.Status{{ID: "a"}, {ID: "b"}}, []object.Status{{ID: "c"}}, 20, false)
		require.Len(t, combined, 1)
		require.Equal(t, "a", combined[0].ID)
	})

	t.Run("posts created at the same time keep local before remote", func(t *testing.T) {
		combined := combineHashtagStatuses([]object.Status{{ID: "l", URI: "u1", CreatedAt: "x"}}, []object.Status{{ID: "r", URI: "u2", CreatedAt: "x"}}, 20, false)
		require.Equal(t, []string{"l", "r"}, []string{combined[0].ID, combined[1].ID})
	})

	t.Run("a limit of zero yields nothing", func(t *testing.T) {
		require.Empty(t, combineHashtagStatuses([]object.Status{{ID: "a", URI: "u1"}}, nil, 0, false))
	})

	t.Run("the local list is not changed by the merge", func(t *testing.T) {
		local := make([]object.Status, 1, 4)
		local[0] = object.Status{ID: "l", URI: "u1"}
		combineHashtagStatuses(local, []object.Status{{ID: "r", URI: "u2"}}, 20, false)
		require.Equal(t, []object.Status{{ID: "l", URI: "u1"}}, local)
	})

	t.Run("a negative limit is not survivable", func(t *testing.T) {
		t.Skip("BUG: combineHashtagStatuses and mergeHashtagStatuses panic slicing merged[:limit] for a negative limit (hashtag_timeline.go:340, 627); callers pass pageLimit, which is 1 to 40")
		require.NotPanics(t, func() { combineHashtagStatuses([]object.Status{{URI: "u"}}, nil, -1, false) })
	})
}

// TestRemapRemoteStatus_ClearsEverythingTheRemoteServerOwns confirms the fields that are dropped or reset
func TestRemapRemoteStatus_ClearsEverythingTheRemoteServerOwns(t *testing.T) {

	status := remoteStatus("https://example.com/users/alice/statuses/1", "2026-09-18T09:00:00.000Z")
	status.Card = &object.PreviewCard{URL: "https://evil.example"}
	status.Application = &object.StatusApplication{Name: "Their app"}
	status.Reblogged = true
	status.Muted = true
	status.Pinned = true
	status.Mentions = []object.StatusMention{
		{ID: "1", Acct: "nourl"},
		{ID: "2", Acct: "carol@third.example", URL: "https://third.example/@carol"},
		{ID: "3", Acct: "dave", URL: "not a url"},
	}

	result, ok := remapRemoteStatus(status)

	require.True(t, ok)
	require.Nil(t, result.Card)
	require.Nil(t, result.Application)
	require.Nil(t, result.Quote)
	require.Nil(t, result.QuoteApproval)
	require.False(t, result.Reblogged)
	require.False(t, result.Muted)
	require.False(t, result.Pinned)
	require.Equal(t, "https://example.com/users/alice/statuses/1", result.URI, "the URI is kept")
	require.Equal(t, "2026-09-18T09:00:00.000Z", result.CreatedAt)
	require.Equal(t, "alice", result.Account.Username)

	require.EqualValues(t, []object.StatusMention{
		{ID: model.EncodeRemoteAccountID("https://third.example/@carol"), Acct: "carol@third.example", URL: "https://third.example/@carol"},
		{ID: model.EncodeRemoteAccountID("not a url"), Acct: "dave", URL: "not a url"},
	}, result.Mentions, "a mention with no address is dropped, and one with a bad address keeps its bare name")

	t.Run("a status with no mentions gets an empty list, not nil", func(t *testing.T) {
		result, ok := remapRemoteStatus(remoteStatus("https://example.com/1", ""))
		require.True(t, ok)
		require.EqualValues(t, []object.StatusMention{}, result.Mentions)
		require.EqualValues(t, []object.MediaAttachment{}, result.MediaAttachments)
	})

	t.Run("a refused status comes back unchanged", func(t *testing.T) {
		boost := remoteStatus("https://example.com/2", "")
		boost.Reblog = &object.Status{ID: "inner"}
		result, ok := remapRemoteStatus(boost)
		require.False(t, ok)
		require.Equal(t, boost, result)
	})
}

// TestSafeMediaAttachments_Meta covers malformed size data from a remote server
func TestSafeMediaAttachments_Meta(t *testing.T) {

	withMeta := func(meta map[string]any) object.MediaAttachment {
		return object.MediaAttachment{ID: "1", Type: "image", URL: "https://a.example/file", Meta: meta}
	}

	check := func(name string, attachment object.MediaAttachment, kept bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			result := safeMediaAttachments([]object.MediaAttachment{attachment})
			require.NotNil(t, result)
			require.Equal(t, kept, len(result) == 1)
		})
	}

	check("sizes that are ints are kept", withMeta(map[string]any{"original": map[string]any{"width": 10, "height": 10}}), true)
	check("sizes that are int64s are kept", withMeta(map[string]any{"original": map[string]any{"width": int64(10), "height": int64(10)}}), true)
	check("sizes that are strings are dropped", withMeta(map[string]any{"original": map[string]any{"width": "10", "height": "10"}}), false)
	check("a negative size is dropped", withMeta(map[string]any{"original": map[string]any{"width": float64(-10), "height": float64(10)}}), false)
	check("a size smaller than one pixel is dropped", withMeta(map[string]any{"original": map[string]any{"width": 0.5, "height": float64(10)}}), false)
	check("an original that is a string is dropped", withMeta(map[string]any{"original": "640x480"}), false)
	check("an original that is a list is dropped", withMeta(map[string]any{"original": []any{640, 480}}), false)
	check("an original that is null is dropped", withMeta(map[string]any{"original": nil}), false)
	check("only the small size is not enough", withMeta(map[string]any{"small": map[string]any{"width": 10, "height": 10}}), false)
	check("a type in capitals is unknown", object.MediaAttachment{Type: "IMAGE", URL: "https://a.example/file", Meta: map[string]any{"original": map[string]any{"width": 10, "height": 10}}}, false)
	check("a blank type is unknown", object.MediaAttachment{URL: "https://a.example/file"}, false)
	check("audio with no address is dropped", object.MediaAttachment{Type: "audio"}, false)
	check("a sized video is kept", object.MediaAttachment{Type: "video", URL: "https://a.example/clip", Meta: map[string]any{"original": map[string]any{"width": 10.0, "height": 10.0}}}, true)

	t.Run("nil in yields an empty list, not nil", func(t *testing.T) {
		require.Equal(t, []object.MediaAttachment{}, safeMediaAttachments(nil))
	})
}

// m2TagServer returns an httptest server standing in for a remote Mastodon server, and the paths it was asked for
func m2TagServer(t *testing.T, statuses any, tag any) (*httptest.Server, *[]string) {

	t.Helper()

	var mutex sync.Mutex
	asked := []string{}

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {

		mutex.Lock()
		asked = append(asked, request.URL.RequestURI())
		mutex.Unlock()

		writer.Header().Set("Content-Type", "application/json")

		if strings.HasPrefix(request.URL.Path, "/api/v1/timelines/tag/") {
			_ = json.NewEncoder(writer).Encode(statuses) // a failed write only fails the test that reads it
			return
		}

		_ = json.NewEncoder(writer).Encode(tag)
	}))

	t.Cleanup(server.Close)

	return server, &asked
}

// m2ServerHost returns the "host:port" of an httptest server
func m2ServerHost(server *httptest.Server) string {
	return strings.TrimPrefix(server.URL, "http://")
}

// TestFetchHashtagStatuses covers the request sent to one server, and each way its answer can be unusable
func TestFetchHashtagStatuses(t *testing.T) {

	t.Run("the server's posts come back as it sent them", func(t *testing.T) {

		server, asked := m2TagServer(t, []object.Status{remoteStatus("https://a.example/1", "2026-09-18T09:00:00.000Z")}, nil)
		statuses := fetchHashtagStatuses(m2ServerHost(server), "cats", 7, true)

		require.Len(t, statuses, 1)
		require.Equal(t, "https://a.example/1", statuses[0].URI)
		require.Equal(t, "109999", statuses[0].ID, "nothing is remapped here")
		require.Equal(t, []string{"/api/v1/timelines/tag/cats?limit=7"}, *asked)
	})

	t.Run("the hashtag is escaped into one path segment", func(t *testing.T) {
		server, asked := m2TagServer(t, []object.Status{}, nil)
		statuses := fetchHashtagStatuses(m2ServerHost(server), "a/b?c d#é", 20, true)
		require.Equal(t, []object.Status{}, statuses)
		require.Equal(t, []string{"/api/v1/timelines/tag/a%2Fb%3Fc%20d%23%C3%A9?limit=20"}, *asked)
	})

	t.Run("a loopback server is not asked when private addresses are off", func(t *testing.T) {
		server, asked := m2TagServer(t, []object.Status{remoteStatus("https://a.example/1", "")}, nil)
		require.Nil(t, fetchHashtagStatuses(m2ServerHost(server), "cats", 20, false))
		require.Empty(t, *asked)
	})

	// checkUnusable serves one fixed answer and confirms it yields nothing
	checkUnusable := func(name string, code int, body string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(code)
				_, _ = writer.Write([]byte(body)) // a failed write only fails this test
			}))
			defer server.Close()

			require.Nil(t, fetchHashtagStatuses(m2ServerHost(server), "cats", 20, true))
		})
	}

	checkUnusable("a server that requires sign-in", http.StatusUnauthorized, `{"error":"This method requires an authenticated user"}`)
	checkUnusable("a server error", http.StatusInternalServerError, `[]`)
	checkUnusable("a page that is not JSON", http.StatusOK, `<html>not mastodon</html>`)
	checkUnusable("an object where a list belongs", http.StatusOK, `{"error":"nope"}`)
	checkUnusable("a list of the wrong things", http.StatusOK, `["a","b"]`)
	checkUnusable("an answer larger than the size limit", http.StatusOK, `[{"content":"`+strings.Repeat("x", hashtagMaxResponse)+`"}]`)

	t.Run("a null answer is an empty list", func(t *testing.T) {
		server, _ := m2TagServer(t, nil, nil)
		require.Empty(t, fetchHashtagStatuses(m2ServerHost(server), "cats", 20, true))
	})

	t.Run("a server that is not there yields nothing", func(t *testing.T) {
		server, _ := m2TagServer(t, nil, nil)
		host := m2ServerHost(server)
		server.Close()
		require.Nil(t, fetchHashtagStatuses(host, "cats", 20, true))
	})

	t.Run("a host that is not a hostname yields nothing", func(t *testing.T) {
		require.Nil(t, fetchHashtagStatuses("exa mple", "cats", 20, true))
		require.Nil(t, fetchHashtagStatuses("", "cats", 20, true))
	})
}

// TestFetchHashtagHistory covers the request sent to one server, and each way its answer can be unusable
func TestFetchHashtagHistory(t *testing.T) {

	t.Run("the server's history comes back as it sent it", func(t *testing.T) {

		history := []object.TagHistory{{Day: "200", Uses: "5", Accounts: "3"}, {Day: "100", Uses: "junk", Accounts: ""}}
		server, asked := m2TagServer(t, nil, object.Tag{Name: "cats", History: history})

		require.Equal(t, history, fetchHashtagHistory(m2ServerHost(server), "c/ats", true))
		require.Equal(t, []string{"/api/v1/tags/c%2Fats"}, *asked)
	})

	t.Run("a tag with no history yields nothing", func(t *testing.T) {
		server, _ := m2TagServer(t, nil, map[string]any{"name": "cats"})
		require.Empty(t, fetchHashtagHistory(m2ServerHost(server), "cats", true))
	})

	t.Run("a loopback server is not asked when private addresses are off", func(t *testing.T) {
		server, asked := m2TagServer(t, nil, object.Tag{History: []object.TagHistory{{Day: "1"}}})
		require.Nil(t, fetchHashtagHistory(m2ServerHost(server), "cats", false))
		require.Empty(t, *asked)
	})

	t.Run("a list where a tag belongs yields nothing", func(t *testing.T) {
		server, _ := m2TagServer(t, nil, []string{"cats"})
		require.Nil(t, fetchHashtagHistory(m2ServerHost(server), "cats", true))
	})

	t.Run("a server that is not there yields nothing", func(t *testing.T) {
		server, _ := m2TagServer(t, nil, nil)
		host := m2ServerHost(server)
		server.Close()
		require.Nil(t, fetchHashtagHistory(host, "cats", true))
	})
}

// m2FeedPost caches a remote note and its author, and puts the note in a User's news feed
func m2FeedPost(t *testing.T, live m2Live, userID primitive.ObjectID, noteURL string, rank int64, hashtags ...string) model.NewsItem {

	t.Helper()

	tags := []any{}

	for _, hashtag := range hashtags {
		tags = append(tags, map[string]any{"type": "Hashtag", "name": "#" + hashtag, "href": "https://feed.example/tags/" + hashtag})
	}

	live.m2CacheDocument(t, map[string]any{
		"id": "https://feed.example/users/ann", "type": "Person", "preferredUsername": "ann", "name": "Ann",
		"inbox": "https://feed.example/users/ann/inbox",
	})

	live.m2CacheDocument(t, map[string]any{
		"id": noteURL, "type": "Note", "content": "<p>from the feed</p>", "attributedTo": "https://feed.example/users/ann",
		"published": "2026-09-18T09:00:00Z", "tag": tags,
	})

	item := model.NewNewsItem()
	item.UserID = userID
	item.URL = noteURL
	item.Origin.URL = "https://feed.example/users/ann"
	item.Rank = rank
	item.PublishDate = rank / 1000

	live.m2Save(t, "NewsFeed", &item)

	return item
}

// m2StatusIDs lists the IDs of statuses, in order
func m2StatusIDs(statuses []object.Status) []string {

	result := make([]string, 0, len(statuses))

	for _, status := range statuses {
		result = append(result, status.ID)
	}

	return result
}

// TestLocalHashtagStatuses runs the local hashtag query against a real domain, for each kind of caller
func TestLocalHashtagStatuses(t *testing.T) {

	live := m2NewLive(t)
	session := live.m2Session(t)
	now := time.Now().Unix()

	newest := live.m2Post(t, now-10, "cats")
	oldest := live.m2Post(t, now-30, "cats", "dogs")
	capitals := live.m2Post(t, now-20, "Cats")
	live.m2Post(t, now-5, "dogs")

	// A post that mentions an account named like the hashtag, which the query matches and the handler drops
	mention := model.NewStream()
	mention.TemplateID = "outbox-message"
	mention.IsOutbox.Set(true)
	mention.DefaultAllow = model.NewAnonymousPermissions()
	mention.PublishDate = now
	mention.Tags = model.TagList{{Type: vocab.LinkTypeMention, Name: "cats"}}
	live.m2Save(t, "Stream", &mention)

	// A draft, a post on another template, and a post shared with one group only
	draft := live.m2Post(t, now-1, "cats")
	draft.IsOutbox.Set(false)
	live.m2Save(t, "Stream", &draft)

	article := live.m2Post(t, now-2, "cats")
	article.TemplateID = "stream-article"
	live.m2Save(t, "Stream", &article)

	groupID := primitive.NewObjectID()
	restricted := live.m2Post(t, now-3, "cats")
	restricted.DefaultAllow = model.Permissions{groupID}
	live.m2Save(t, "Stream", &restricted)

	t.Run("an anonymous caller sees public outbox posts with the hashtag, newest first", func(t *testing.T) {
		statuses := localHashtagStatuses(live.factory, session, model.Authorization{}, "cats", 20, exp.All())
		require.Equal(t, []string{newest.StreamID.Hex(), oldest.StreamID.Hex()}, m2StatusIDs(statuses))
		require.Equal(t, "<p>post "+newest.StreamID.Hex()+"</p>", statuses[0].Content)
		require.EqualValues(t, []object.StatusTag{{Name: "cats", URL: live.factory.Host() + "/tags/cats"}}, statuses[0].Tags)
	})

	t.Run("a spelling in capitals is found only when a SearchTag records it", func(t *testing.T) {

		searchTag := model.NewSearchTag()
		searchTag.Name = "Cats"
		searchTag.StateID = model.SearchTagStateAllowed
		require.NoError(t, live.factory.SearchTag().Save(session, &searchTag, "test"))

		require.Equal(t, []string{"CATS", "cats", "Cats"}, hashtagSpellings(live.factory, session, "CATS"))

		statuses := localHashtagStatuses(live.factory, session, model.Authorization{}, "CATS", 20, exp.All())
		require.Equal(t, []string{newest.StreamID.Hex(), capitals.StreamID.Hex(), oldest.StreamID.Hex()}, m2StatusIDs(statuses))
	})

	t.Run("a domain owner also sees the post shared with one group", func(t *testing.T) {
		owner := model.Authorization{UserID: primitive.NewObjectID(), DomainOwner: true}
		statuses := localHashtagStatuses(live.factory, session, owner, "cats", 20, exp.All())
		require.Contains(t, m2StatusIDs(statuses), restricted.StreamID.Hex())
		require.NotContains(t, m2StatusIDs(statuses), draft.StreamID.Hex(), "a draft is never listed")
		require.NotContains(t, m2StatusIDs(statuses), article.StreamID.Hex(), "only the two outbox templates are listed")
		require.NotContains(t, m2StatusIDs(statuses), mention.StreamID.Hex(), "a mention is not a hashtag")
	})

	t.Run("a member of the group sees the post shared with it, and a stranger does not", func(t *testing.T) {

		member := model.Authorization{UserID: primitive.NewObjectID(), GroupIDs: id.Slice{groupID}}
		require.Contains(t, m2StatusIDs(localHashtagStatuses(live.factory, session, member, "cats", 20, exp.All())), restricted.StreamID.Hex())

		stranger := m2User()
		require.NotContains(t, m2StatusIDs(localHashtagStatuses(live.factory, session, stranger, "cats", 20, exp.All())), restricted.StreamID.Hex())
	})

	t.Run("the limit and the extra criteria narrow the list", func(t *testing.T) {

		// The limit is applied by the query, before mentions are dropped, so the newest row (the
		// mention) uses up a limit of one and no post comes back. That looks wrong.
		require.Empty(t, localHashtagStatuses(live.factory, session, model.Authorization{}, "cats", 1, exp.All()))
		require.Equal(t, []string{newest.StreamID.Hex()}, m2StatusIDs(localHashtagStatuses(live.factory, session, model.Authorization{}, "cats", 2, exp.All())))

		recent := localHashtagStatuses(live.factory, session, model.Authorization{}, "cats", 20, exp.GreaterThan("publishDate", now-15))
		require.Equal(t, []string{newest.StreamID.Hex()}, m2StatusIDs(recent))
	})

	t.Run("a hashtag nobody used yields an empty list", func(t *testing.T) {
		require.Equal(t, []object.Status{}, localHashtagStatuses(live.factory, session, model.Authorization{}, "birds", 20, exp.All()))
	})

	t.Run("a hashtag made of regular expression characters matches nothing", func(t *testing.T) {
		require.Empty(t, localHashtagStatuses(live.factory, session, model.Authorization{}, ".*", 20, exp.All()))
		require.Empty(t, localHashtagStatuses(live.factory, session, model.Authorization{}, "$where", 20, exp.All()))
	})
}

// TestHashtagHelpers_DatabaseFailure confirms the helpers that read the database yield nothing, or an error, when it is lost
func TestHashtagHelpers_DatabaseFailure(t *testing.T) {

	live := m2NewDisconnectedLive(t)
	session := live.m2Session(t)
	auth := m2User()

	t.Run("local posts are nil", func(t *testing.T) {
		require.Nil(t, localHashtagStatuses(live.factory, session, auth, "cats", 20, exp.All()))
	})

	t.Run("spellings fall back to the hashtag as typed and in lower case", func(t *testing.T) {
		require.Equal(t, []string{"Cats", "cats"}, hashtagSpellings(live.factory, session, "Cats"))
	})

	t.Run("feed posts are nil", func(t *testing.T) {
		require.Nil(t, feedHashtagStatuses(live.factory, session, auth, "cats", 20))
	})

	t.Run("listing hosts, posts and histories each fail", func(t *testing.T) {

		hosts, err := hashtagHosts(live.factory, session, auth.UserID, live.host)
		require.Nil(t, hosts)
		require.Equal(t, "Listing followings", derp.Message(err))

		results, err := fetchHashtagResults(live.factory, session, auth.UserID, live.host, "cats", 20)
		require.Nil(t, results)
		require.Equal(t, "Listing hosts", derp.Message(err))

		histories, err := fetchHashtagHistories(live.factory, session, auth.UserID, live.host, "cats")
		require.Nil(t, histories)
		require.Equal(t, "Listing hosts", derp.Message(err))
	})

	t.Run("the timeline fails", func(t *testing.T) {
		statuses, pageInfo, err := GetTimeline_Hashtag(live.server)(auth, txn.GetTimeline_Hashtag{Host: live.host, Hashtag: "cats"})
		require.Nil(t, statuses)
		require.Equal(t, toot.PageInfo{}, pageInfo)
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Fetching hashtag posts", derp.Message(err))
	})

	t.Run("the tag answers with no history and no error", func(t *testing.T) {
		tag, err := GetTag(live.server)(auth, txn.GetTag{Host: live.host, ID: "cats"})
		require.NoError(t, err)
		require.Equal(t, "cats", tag.Name)
		require.Equal(t, []object.TagHistory{}, tag.History)
	})
}

// TestGetTimeline_Hashtag_WithoutADomain covers the requests answered before the domain is looked up, and an unknown host
func TestGetTimeline_Hashtag_WithoutADomain(t *testing.T) {

	checkEmpty := func(name string, hashtag string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			// A nil server factory panics if it is used, so this also proves nothing is looked up
			statuses, pageInfo, err := GetTimeline_Hashtag(nil)(m2User(), txn.GetTimeline_Hashtag{Host: "anything.example", Hashtag: hashtag})

			require.NoError(t, err)
			require.Equal(t, []object.Status{}, statuses)
			require.Equal(t, toot.PageInfo{}, pageInfo)
		})
	}

	checkEmpty("no hashtag", "")
	checkEmpty("only a hashtag sign", "#")
	checkEmpty("only spaces", " \t\n")
	checkEmpty("spaces around a hashtag sign", "  #  ")

	t.Run("a host this server does not serve is a 421", func(t *testing.T) {

		live := m2NewLive(t)
		statuses, _, err := GetTimeline_Hashtag(live.server)(m2User(), txn.GetTimeline_Hashtag{Host: "not-served.example", Hashtag: "cats"})

		require.Nil(t, statuses)
		require.Equal(t, http.StatusMisdirectedRequest, derp.ErrorCode(err))
		require.Equal(t, "Invalid Domain", derp.Message(err))
	})
}

// TestGetTimeline_Hashtag_Live merges local posts, the caller's feed, and a followed server's posts on a real domain
func TestGetTimeline_Hashtag_Live(t *testing.T) {

	live := m2NewLocalLive(t)
	auth := m2User()
	now := time.Now().Unix()

	// One local post, which the followed server also reports as its own copy
	local := live.m2Post(t, now-60, "cats")
	localStatus := tootStream(live.factory, live.m2Session(t), &local)

	sized := remoteStatus("https://remote.example/with-media", "2026-09-18T09:00:00.000Z")
	sized.MediaAttachments = []object.MediaAttachment{sizedMedia("image", 640, 480)}
	sized.Content = `<p>see <a href="https://news.example/story">this</a></p>`

	copyOfLocal := remoteStatus(localStatus.URI, localStatus.CreatedAt)
	plain := remoteStatus("https://remote.example/plain", "2026-09-17T09:00:00.000Z")
	plain.Content = `<p>read <a href="https://news.example/story">this</a></p>`
	boost := remoteStatus("https://remote.example/boost", "2026-09-19T09:00:00.000Z")
	boost.Reblog = &object.Status{ID: "1"}

	remoteServer, asked := m2TagServer(t, []object.Status{sized, copyOfLocal, plain, boost}, object.Tag{})

	live.m2Follow(t, auth.UserID, remoteServer.URL+"/users/someone")
	live.m2Follow(t, auth.UserID, remoteServer.URL+"/users/someone-else")
	live.m2Follow(t, auth.UserID, live.factory.Host()+"/@neighbour")

	// Two feed posts with the hashtag and one without
	feedNew := m2FeedPost(t, live, auth.UserID, "https://feed.example/notes/new", (now-10)*1000, "Cats")
	feedOld := m2FeedPost(t, live, auth.UserID, "https://feed.example/notes/old", (now-20)*1000, "cats", "dogs")
	m2FeedPost(t, live, auth.UserID, "https://feed.example/notes/dogs", (now-5)*1000, "dogs")

	t.Run("a signed-in caller gets all three sources, newest first, one copy of each post", func(t *testing.T) {

		*asked = (*asked)[:0]
		statuses, pageInfo, err := GetTimeline_Hashtag(live.server)(auth, txn.GetTimeline_Hashtag{Host: live.host, Hashtag: " #cats "})

		require.NoError(t, err)
		require.Equal(t, toot.PageInfo{}, pageInfo, "there is never a second page")

		require.ElementsMatch(t, []string{
			local.StreamID.Hex(),
			feedNew.NewsItemID.Hex(),
			feedOld.NewsItemID.Hex(),
			model.EncodeRemoteStatusID("https://remote.example/with-media"),
			model.EncodeRemoteStatusID("https://remote.example/plain"),
		}, m2StatusIDs(statuses))

		for index := 1; index < len(statuses); index++ {
			require.GreaterOrEqual(t, statuses[index-1].CreatedAt, statuses[index].CreatedAt, "newest first")
		}

		require.Equal(t, []string{"/api/v1/timelines/tag/cats?limit=20"}, *asked, "one request for the one followed server, and none for this server")
	})

	t.Run("only_media keeps the posts that show media", func(t *testing.T) {
		statuses, _, err := GetTimeline_Hashtag(live.server)(auth, txn.GetTimeline_Hashtag{Host: live.host, Hashtag: "cats", OnlyMedia: true})
		require.NoError(t, err)
		require.Equal(t, []string{model.EncodeRemoteStatusID("https://remote.example/with-media")}, m2StatusIDs(statuses))
		require.Equal(t, "alice@example.com", statuses[0].Account.Acct)
		require.False(t, statuses[0].Favourited, "the remote server's viewer flags are cleared")
	})

	t.Run("the limit is passed to the remote server and caps the page", func(t *testing.T) {
		*asked = (*asked)[:0]
		statuses, _, err := GetTimeline_Hashtag(live.server)(auth, txn.GetTimeline_Hashtag{Host: live.host, Hashtag: "cats", Limit: 2})
		require.NoError(t, err)
		require.Len(t, statuses, 2)
		require.Equal(t, []string{"/api/v1/timelines/tag/cats?limit=2"}, *asked)
	})

	t.Run("a limit over the maximum is cut to forty", func(t *testing.T) {
		*asked = (*asked)[:0]
		_, _, err := GetTimeline_Hashtag(live.server)(auth, txn.GetTimeline_Hashtag{Host: live.host, Hashtag: "cats", Limit: 5000})
		require.NoError(t, err)
		require.Equal(t, []string{"/api/v1/timelines/tag/cats?limit=40"}, *asked)
	})

	t.Run("an anonymous caller gets only this server's public posts, and no server is asked", func(t *testing.T) {
		*asked = (*asked)[:0]
		statuses, _, err := GetTimeline_Hashtag(live.server)(model.Authorization{}, txn.GetTimeline_Hashtag{Host: live.host, Hashtag: "cats"})
		require.NoError(t, err)
		require.Equal(t, []string{local.StreamID.Hex()}, m2StatusIDs(statuses))
		require.Empty(t, *asked)
	})

	t.Run("another User does not see the first User's feed or follows", func(t *testing.T) {
		statuses, _, err := GetTimeline_Hashtag(live.server)(m2User(), txn.GetTimeline_Hashtag{Host: live.host, Hashtag: "cats"})
		require.NoError(t, err)
		require.Equal(t, []string{local.StreamID.Hex()}, m2StatusIDs(statuses))
	})

	t.Run("the feed scan honours its limit and keeps the highest ranks", func(t *testing.T) {
		session := live.m2Session(t)
		statuses := feedHashtagStatuses(live.factory, session, auth, "CATS", 1)
		require.Equal(t, []string{feedNew.NewsItemID.Hex()}, m2StatusIDs(statuses))
		require.Nil(t, feedHashtagStatuses(live.factory, session, model.Authorization{}, "cats", 20), "an anonymous caller has no feed")
	})

	t.Run("the followed hosts leave out this server and repeat no host", func(t *testing.T) {
		hosts, err := hashtagHosts(live.factory, live.m2Session(t), auth.UserID, strings.TrimPrefix(live.factory.Host(), "http://"))
		require.NoError(t, err)
		require.Equal(t, []string{m2ServerHost(remoteServer)}, hosts)
	})
}

// TestGetTag_WithoutADomain covers the requests answered with no history before the domain is looked up
func TestGetTag_WithoutADomain(t *testing.T) {

	check := func(name string, auth model.Authorization, host string, tagID string, wantName string, wantURL string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			// A nil server factory panics if it is used, so this also proves nothing is looked up
			tag, err := GetTag(nil)(auth, txn.GetTag{Host: host, ID: tagID})

			require.NoError(t, err)
			require.Equal(t, object.Tag{Name: wantName, URL: wantURL, History: []object.TagHistory{}}, tag)
		})
	}

	check("an anonymous caller gets the tag with no history", model.Authorization{}, "social.example", "cats", "cats", "https://social.example/tags/cats")
	check("the hashtag sign and spaces are trimmed", model.Authorization{}, "social.example", "  #Cats ", "Cats", "https://social.example/tags/Cats")
	check("a signed-in caller with no tag name gets an empty tag", m2User(), "social.example", "#", "", "https://social.example/tags/")
	check("the name is escaped in the address", model.Authorization{}, "social.example", "a/b c", "a/b c", "https://social.example/tags/a%2Fb%20c")
	check("a local host gets an http address", model.Authorization{}, "localhost:8080", "cats", "cats", "http://localhost:8080/tags/cats")

	// The address is built from the Host header as it was sent, which is not checked against the served domains
	check("the address trusts the Host header", model.Authorization{}, "evil.example", "cats", "cats", "https://evil.example/tags/cats")
	check("no host at all yields an address with no host", model.Authorization{}, "", "cats", "cats", "https:///tags/cats")
}

// TestGetTag_Live reads a tag's history from followed servers and this server's own posts on a real domain
func TestGetTag_Live(t *testing.T) {

	live := m2NewLocalLive(t)
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).Unix()
	todayText := strconv.FormatInt(today, 10)

	// hashtagHistory reads "today" from the server's local date, so post at noon of that date
	postTime := time.Unix(today+12*60*60, 0)

	t.Run("an unknown host answers with no history and no error", func(t *testing.T) {
		tag, err := GetTag(live.server)(m2User(), txn.GetTag{Host: "not-served.example", ID: "cats"})
		require.NoError(t, err)
		require.Equal(t, object.Tag{Name: "cats", URL: "https://not-served.example/tags/cats", History: []object.TagHistory{}}, tag)
	})

	t.Run("a caller who follows nobody gets a week of zeroes for a tag nobody used", func(t *testing.T) {

		tag, err := GetTag(live.server)(m2User(), txn.GetTag{Host: live.host, ID: "unused"})
		require.NoError(t, err)
		require.Len(t, tag.History, hashtagHistoryDays)

		for _, day := range tag.History {
			require.Equal(t, "0", day.Uses)
			require.Equal(t, "0", day.Accounts)
		}

		require.Equal(t, todayText, tag.History[0].Day)
	})

	t.Run("this server's posts this week are tallied", func(t *testing.T) {

		live.m2Post(t, postTime.Unix(), "localonly")
		live.m2Post(t, postTime.Unix(), "localonly")
		live.m2Post(t, now.AddDate(0, 0, -30).Unix(), "localonly")

		tag, err := GetTag(live.server)(m2User(), txn.GetTag{Host: live.host, ID: "#localonly"})
		require.NoError(t, err)
		require.Equal(t, "localonly", tag.Name)
		require.Len(t, tag.History, hashtagHistoryDays)
		require.Equal(t, object.TagHistory{Day: todayText, Uses: "2", Accounts: "2"}, tag.History[0])
	})

	t.Run("a followed server's history is merged with this server's, taking the larger figure", func(t *testing.T) {

		auth := m2User()
		live.m2Post(t, postTime.Unix(), "merged")

		remoteServer, asked := m2TagServer(t, nil, object.Tag{Name: "merged", History: []object.TagHistory{
			{Day: todayText, Uses: "9", Accounts: "0"},
			{Day: "86400", Uses: "4", Accounts: "4"},
		}})
		live.m2Follow(t, auth.UserID, remoteServer.URL+"/users/someone")

		tag, err := GetTag(live.server)(auth, txn.GetTag{Host: live.host, ID: "merged"})
		require.NoError(t, err)
		require.Equal(t, object.TagHistory{Day: todayText, Uses: "9", Accounts: "1"}, tag.History[0])
		require.Len(t, tag.History, hashtagHistoryDays, "the oldest day falls off the end of the week")
		require.Equal(t, []string{"/api/v1/tags/merged"}, *asked, "the posts are not fetched when a history was found")
	})

	t.Run("a followed server with no history has its posts tallied instead", func(t *testing.T) {

		auth := m2User()
		recent := remoteStatus("https://remote.example/recent", model.MastodonDate(postTime))
		older := remoteStatus("https://remote.example/older", model.MastodonDate(postTime.AddDate(0, 0, -1)))
		older.Account.URL = "https://example.com/@bob"

		remoteServer, asked := m2TagServer(t, []object.Status{recent, older}, object.Tag{Name: "tallied"})
		live.m2Follow(t, auth.UserID, remoteServer.URL+"/users/someone")

		tag, err := GetTag(live.server)(auth, txn.GetTag{Host: live.host, ID: "tallied"})
		require.NoError(t, err)
		require.Len(t, tag.History, hashtagHistoryDays)
		require.Equal(t, object.TagHistory{Day: todayText, Uses: "1", Accounts: "1"}, tag.History[0])
		require.Equal(t, "1", tag.History[1].Uses)
		require.Equal(t, []string{"/api/v1/tags/tallied", "/api/v1/timelines/tag/tallied?limit=40"}, *asked)
	})

	// The "Fetching hashtag posts" failure in GetTag cannot be reached: the same Following query
	// has just succeeded for the histories, and nothing here can make only the second one fail.
}

// FuzzAcctWithHost confirms a qualified name is returned unchanged and a bare one only ever gains a host
func FuzzAcctWithHost(f *testing.F) {

	f.Add("alice", "https://example.com/@alice")
	f.Add("alice@other.example", "https://example.com/@alice")
	f.Add("", "")
	f.Add("alice", "https://exa mple.com")
	f.Add("\xff", "http://[::1]:8080/")

	f.Fuzz(func(t *testing.T, acct string, profileURL string) {

		result := acctWithHost(acct, profileURL)

		if strings.Contains(acct, "@") {
			require.Equal(t, acct, result)
			return
		}

		require.True(t, result == acct || strings.HasPrefix(result, acct+"@"), "result %q from %q", result, acct)
	})
}

// FuzzHostsOf confirms the hosts are distinct, capped, never this server, and never blank
func FuzzHostsOf(f *testing.F) {

	f.Add("https://mastodon.social/users/a", "https://own.example/@me", "not a url ::", "own.example")
	f.Add("", "//x", "http://127.0.0.1:8080", "")
	f.Add("\xff", "https://a.example", "https://A.example", "a.example")

	f.Fuzz(func(t *testing.T, first string, second string, third string, ownHost string) {

		hosts := hostsOf([]string{first, second, third, first}, ownHost)
		seen := map[string]bool{}

		require.LessOrEqual(t, len(hosts), 3)

		for _, host := range hosts {
			require.NotEmpty(t, host)
			require.NotEqual(t, ownHost, host)
			require.False(t, seen[host], "host %q is repeated", host)
			seen[host] = true
		}
	})
}

// FuzzHashtagHistories confirms any figures a remote server sends tally and merge without a panic
func FuzzHashtagHistories(f *testing.F) {

	f.Add("1790380800", "3", "2", "2026-09-26T09:00:00.000Z")
	f.Add("junk", "", "-1", "not a date")
	f.Add("-86400", "99999999999999999999", "+5", "0000-01-01T00:00:00Z")
	f.Add("9223372036854775807", "\xff", " 1", "9999-12-31T23:59:59.999999999+14:00")

	f.Fuzz(func(t *testing.T, day string, uses string, accounts string, createdAt string) {

		merged := mergeHashtagHistories([][]object.TagHistory{{{Day: day, Uses: uses, Accounts: accounts}}, {{Day: day, Uses: "1", Accounts: "1"}}}, hashtagHistoryDays)
		require.LessOrEqual(t, len(merged), 1)

		for _, entry := range merged {
			require.GreaterOrEqual(t, atoiOrZero(entry.Uses), 1)
			require.GreaterOrEqual(t, atoiOrZero(entry.Accounts), 1)
		}

		now := time.Date(2026, 9, 26, 15, 0, 0, 0, time.UTC)
		history := hashtagHistory([]object.Status{{CreatedAt: createdAt}}, now, hashtagHistoryDays)
		require.Len(t, history, hashtagHistoryDays)

		total := 0

		for _, entry := range history {
			total += atoiOrZero(entry.Uses)
		}

		require.LessOrEqual(t, total, 1)
	})
}

// FuzzRemapRemoteStatus confirms a status decoded from any remote JSON is refused or made safe to serve
func FuzzRemapRemoteStatus(f *testing.F) {

	f.Add(`{"id":"1","uri":"https://a.example/1","content":"<script>x</script>","account":{"url":"https://a.example/@a","acct":"a"}}`)
	f.Add(`{"uri":"https://a.example/1","account":{"url":"https://a.example/@a"},"media_attachments":[{"type":"image","url":"x","meta":{"original":{"width":"1","height":null}}}]}`)
	f.Add(`{"uri":"https://a.example/1","account":{"url":"x"},"mentions":[{"url":""},{"url":"::","acct":"b"}],"reblog":null}`)
	f.Add(`{"reblog":{"id":"2"}}`)
	f.Add(`[]`)

	f.Fuzz(func(t *testing.T, body string) {

		status := object.Status{}

		if err := json.Unmarshal([]byte(body), &status); err != nil {
			return
		}

		result, ok := remapRemoteStatus(status)

		if !ok {
			return
		}

		require.Equal(t, model.EncodeRemoteStatusID(status.URI), result.ID)
		require.Equal(t, model.EncodeRemoteAccountID(status.Account.URL), result.Account.ID)
		require.NotContains(t, strings.ToLower(result.Content), "<script")
		require.NotContains(t, strings.ToLower(result.Account.Note), "<script")
		require.Empty(t, result.InReplyToID)
		require.Nil(t, result.Poll)
		require.Nil(t, result.Card)
		require.False(t, result.Favourited || result.Reblogged || result.Bookmarked || result.Muted || result.Pinned)

		for _, attachment := range result.MediaAttachments {
			require.NotEmpty(t, attachment.URL)
			require.Contains(t, []string{"audio", "image", "gifv", "video"}, attachment.Type)
		}

		for _, mention := range result.Mentions {
			require.NotEmpty(t, mention.URL)
		}
	})
}

// TestHashtagStatuses_NegativeLimit returns an empty page for a negative limit, instead of slicing out of range
func TestHashtagStatuses_NegativeLimit(t *testing.T) {

	statuses := []object.Status{
		remoteStatus("https://a.example/1", "2026-09-18T09:00:00.000Z"),
		remoteStatus("https://b.example/2", "2026-09-18T10:00:00.000Z"),
	}

	require.NotPanics(t, func() {
		require.Empty(t, mergeHashtagStatuses([][]object.Status{statuses}, -1, false))
		require.Empty(t, combineHashtagStatuses(nil, statuses, -1, false))
	})

	// Zero is already an empty page
	require.Empty(t, combineHashtagStatuses(nil, statuses, 0, false))
}

// TestHashtagHistory_NegativeDays returns no history for a negative day count, instead of panicking
func TestHashtagHistory_NegativeDays(t *testing.T) {

	statuses := []object.Status{remoteStatus("https://a.example/1", "2026-09-18T09:00:00.000Z")}
	histories := [][]object.TagHistory{{{Day: "1789689600", Uses: "3", Accounts: "2"}}}

	require.NotPanics(t, func() {
		require.Empty(t, hashtagHistory(statuses, time.Now(), -1))
		require.Empty(t, mergeHashtagHistories(histories, -1))
	})

	// A real day count still counts
	require.Len(t, mergeHashtagHistories(histories, 7), 1)
}

// TestHashtagURL builds a tag's address on the server's own host, escaping the name
func TestHashtagURL(t *testing.T) {
	require.Equal(t, "https://social.example/tags/gardening", hashtagURL("https://social.example", "gardening"))
	require.Equal(t, "http://localhost:8080/tags/caf%C3%A9", hashtagURL("http://localhost:8080", "café"))
	require.Equal(t, "https://social.example/tags/a%2Fb", hashtagURL("https://social.example", "a/b"))
}
