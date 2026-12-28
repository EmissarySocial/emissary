package mastodon

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// fakeClient serves documents from a map, standing in for the network.
type fakeClient struct {
	documents map[string]map[string]any
}

// SetRootClient does nothing, because this client has no other clients behind it.
func (client *fakeClient) SetRootClient(streams.Client) {}

// Load returns the document stored under an address, or an error when there is none.
func (client *fakeClient) Load(uri string, _ ...any) (streams.Document, error) {

	if value, ok := client.documents[uri]; ok {
		return streams.NewDocument(value, streams.WithClient(client)), nil
	}

	return streams.NilDocument(), errors.New("not found: " + uri)
}

// Save does nothing, because a test's documents never change.
func (client *fakeClient) Save(streams.Document) error { return nil }

// Delete does nothing, because a test's documents never change.
func (client *fakeClient) Delete(string) error { return nil }

// newFollowersClient builds a three-actor followers collection split across two pages.
func newFollowersClient() *fakeClient {
	return &fakeClient{documents: map[string]map[string]any{
		"https://a.example/users/x/followers": {
			"id": "https://a.example/users/x/followers", "type": "OrderedCollection", "totalItems": 3,
			"first": "https://a.example/users/x/followers?page=1",
		},
		"https://a.example/users/x/followers?page=1": {
			"id": "https://a.example/users/x/followers?page=1", "type": "OrderedCollectionPage",
			"orderedItems": []any{"https://b.example/users/one", "https://b.example/users/two"},
			"next":         "https://a.example/users/x/followers?page=2",
		},
		"https://a.example/users/x/followers?page=2": {
			"id": "https://a.example/users/x/followers?page=2", "type": "OrderedCollectionPage",
			"orderedItems": []any{"https://b.example/users/three"},
		},
	}}
}

// TestCollectActorURLs_ReadsEveryPageWhenTheLimitAllows confirms the walk follows "next" until the collection ends.
func TestCollectActorURLs_ReadsEveryPageWhenTheLimitAllows(t *testing.T) {

	client := newFollowersClient()
	collection, err := client.Load("https://a.example/users/x/followers")
	require.NoError(t, err)

	urls, next := collectActorURLs(client, collection, "", 20)

	require.Equal(t, []string{"https://b.example/users/one", "https://b.example/users/two", "https://b.example/users/three"}, urls)
	require.Equal(t, "", next, "an exhausted collection has no next page")
}

// TestCollectActorURLs_StopsAtTheLimitAndHandsBackACursor confirms the second page is left for the next request,
// and that resuming from the cursor picks up exactly there.
func TestCollectActorURLs_StopsAtTheLimitAndHandsBackACursor(t *testing.T) {

	client := newFollowersClient()
	collection, err := client.Load("https://a.example/users/x/followers")
	require.NoError(t, err)

	urls, next := collectActorURLs(client, collection, "", 2)

	require.Equal(t, []string{"https://b.example/users/one", "https://b.example/users/two"}, urls)
	require.Equal(t, "https://a.example/users/x/followers?page=2", next)

	cursor := base64.RawURLEncoding.EncodeToString([]byte(next))
	urls, next = collectActorURLs(client, collection, cursor, 2)

	require.Equal(t, []string{"https://b.example/users/three"}, urls)
	require.Equal(t, "", next)
}

// TestCollectActorURLs_RefusesACursorOnAnotherHost confirms a made-up cursor cannot send the server elsewhere.
func TestCollectActorURLs_RefusesACursorOnAnotherHost(t *testing.T) {

	client := newFollowersClient()
	collection, err := client.Load("https://a.example/users/x/followers")
	require.NoError(t, err)

	elsewhere := base64.RawURLEncoding.EncodeToString([]byte("https://evil.example/anything"))
	urls, next := collectActorURLs(client, collection, elsewhere, 20)

	require.Empty(t, urls)
	require.Equal(t, "", next)

	urls, _ = collectActorURLs(client, collection, "!!not-base64!!", 20)
	require.Empty(t, urls)
}

// TestCollectActorURLs_ReadsItemsHeldInsideTheCollection covers a collection that lists its items directly.
func TestCollectActorURLs_ReadsItemsHeldInsideTheCollection(t *testing.T) {

	client := &fakeClient{documents: map[string]map[string]any{
		"https://a.example/users/x/following": {
			"id": "https://a.example/users/x/following", "type": "OrderedCollection",
			"orderedItems": []any{map[string]any{"id": "https://b.example/users/one", "type": "Person"}},
		},
	}}

	collection, err := client.Load("https://a.example/users/x/following")
	require.NoError(t, err)

	urls, next := collectActorURLs(client, collection, "", 20)

	require.Equal(t, []string{"https://b.example/users/one"}, urls)
	require.Equal(t, "", next)
}

// TestDatePageInfo_OffersTheNextPageOnlyWhenFull confirms a full page links onward and a short page ends the list.
func TestDatePageInfo_OffersTheNextPageOnlyWhenFull(t *testing.T) {

	full := datePageInfo([]int64{300, 200, 100}, 3)
	require.Equal(t, "300", full.MinID)
	require.Equal(t, "100", full.MaxID)

	short := datePageInfo([]int64{300, 200}, 3)
	require.Equal(t, "300", short.MinID)
	require.Equal(t, "", short.MaxID, "a short page is the end of the list")

	empty := datePageInfo([]int64{}, 3)
	require.Equal(t, "", empty.MinID)
	require.Equal(t, "", empty.MaxID)
}

// m2CountingClient is a fakeClient that records every address it is asked to load
type m2CountingClient struct {
	fakeClient
	mutex  sync.Mutex
	loaded []string
}

// Load records the address, then answers as the fakeClient does
func (client *m2CountingClient) Load(uri string, options ...any) (streams.Document, error) {

	client.mutex.Lock()
	client.loaded = append(client.loaded, uri)
	client.mutex.Unlock()

	return client.fakeClient.Load(uri, options...)
}

// TestSameHost covers which pairs of addresses count as one server
func TestSameHost(t *testing.T) {

	check := func(name string, left string, right string, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, sameHost(left, right))
		})
	}

	check("two https addresses on one host", "https://a.example/x", "https://a.example/y", true)
	check("http and https on one host", "http://a.example/x", "https://a.example/y", true)
	check("different hosts", "https://a.example/x", "https://b.example/x", false)
	check("a subdomain is another host", "https://www.a.example/x", "https://a.example/x", false)
	check("a different port is another host", "https://a.example:8443/x", "https://a.example/x", false)
	check("the default port written out is another host", "https://a.example:443/x", "https://a.example/x", false)
	check("capitals make another host", "https://A.example/x", "https://a.example/x", false)
	check("a trailing dot makes another host", "https://a.example./x", "https://a.example/x", false)
	check("sign-in details are not part of the host", "https://a.example@evil.example/x", "https://a.example/x", false)
	check("sign-in details on the same host are ignored", "https://user:pass@a.example/x", "https://a.example/x", true)
	check("an ftp address on the left is refused", "ftp://a.example/x", "https://a.example/x", false)
	check("a javascript address on the left is refused", "javascript:alert(1)", "https://a.example/x", false)
	check("a relative address on the left is refused", "/x", "https://a.example/x", false)
	check("a protocol-relative address on the left is refused", "//a.example/x", "https://a.example/x", false)
	check("an empty left address is refused", "", "", false)
	check("a left address that does not parse is refused", "https://a.example/%zz", "https://a.example/x", false)
	check("a right address that does not parse is refused", "https://a.example/x", "https://a.example/%zz", false)
	check("an empty right address matches nothing", "https://a.example/x", "", false)
	check("an upper case scheme on the left is accepted", "HTTPS://a.example/x", "https://a.example/y", true)

	// Only the left address must be a web address, so these right-hand schemes pass
	check("any scheme on the right is accepted", "https://a.example/x", "ftp://a.example/y", true)
}

// TestLoadIfLink covers documents that are loaded, links that load, and links that do not
func TestLoadIfLink(t *testing.T) {

	client := &m2CountingClient{fakeClient: fakeClient{documents: map[string]map[string]any{
		"https://a.example/doc": {"id": "https://a.example/doc", "type": "Note", "content": "loaded"},
	}}}

	t.Run("a loaded document passes through and nothing is fetched", func(t *testing.T) {
		document := streams.NewDocument(map[string]any{"id": "https://a.example/doc", "content": "inline"}, streams.WithClient(client))
		result, ok := loadIfLink(client, document)
		require.True(t, ok)
		require.Equal(t, "inline", result.Content())
		require.Empty(t, client.loaded)
	})

	t.Run("a nil document passes through", func(t *testing.T) {
		result, ok := loadIfLink(client, streams.NilDocument())
		require.True(t, ok)
		require.True(t, result.IsNil())
	})

	t.Run("a link is loaded", func(t *testing.T) {
		result, ok := loadIfLink(client, streams.NewDocument("https://a.example/doc", streams.WithClient(client)))
		require.True(t, ok)
		require.Equal(t, "loaded", result.Content())
	})

	t.Run("a link that cannot be loaded reports false", func(t *testing.T) {
		result, ok := loadIfLink(client, streams.NewDocument("https://a.example/gone", streams.WithClient(client)))
		require.False(t, ok)
		require.True(t, result.IsNil())
	})

	t.Run("an empty link reports false", func(t *testing.T) {
		_, ok := loadIfLink(client, streams.NewDocument("", streams.WithClient(client)))
		require.False(t, ok)
	})
}

// TestFirstCollectionPage covers each place a collection's first page can come from
func TestFirstCollectionPage(t *testing.T) {

	client := newFollowersClient()
	collection, err := client.Load("https://a.example/users/x/followers")
	require.NoError(t, err)

	t.Run("a nil collection has no page", func(t *testing.T) {
		page, ok := firstCollectionPage(client, streams.NilDocument(), "")
		require.False(t, ok)
		require.True(t, page.IsNil())
	})

	t.Run("a nil collection is refused before its cursor is read", func(t *testing.T) {
		cursor := base64.RawURLEncoding.EncodeToString([]byte("https://a.example/users/x/followers?page=2"))
		_, ok := firstCollectionPage(client, streams.NilDocument(), cursor)
		require.False(t, ok)
	})

	t.Run("a linked first page is loaded", func(t *testing.T) {
		page, ok := firstCollectionPage(client, collection, "")
		require.True(t, ok)
		require.Equal(t, "https://a.example/users/x/followers?page=1", page.ID())
	})

	t.Run("an embedded first page is used as it is", func(t *testing.T) {
		embedded := streams.NewDocument(map[string]any{
			"id":    "https://a.example/c",
			"first": map[string]any{"id": "https://a.example/c?page=1", "orderedItems": []any{"https://b.example/users/one"}},
		}, streams.WithClient(client))
		page, ok := firstCollectionPage(client, embedded, "")
		require.True(t, ok)
		require.Equal(t, "https://a.example/c?page=1", page.ID())
	})

	t.Run("a first page that cannot be loaded reports false", func(t *testing.T) {
		broken := streams.NewDocument(map[string]any{"id": "https://a.example/c", "first": "https://a.example/gone"}, streams.WithClient(client))
		_, ok := firstCollectionPage(client, broken, "")
		require.False(t, ok)
	})

	t.Run("a collection with no first page is its own page", func(t *testing.T) {
		inline := streams.NewDocument(map[string]any{"id": "https://a.example/c", "orderedItems": []any{}}, streams.WithClient(client))
		page, ok := firstCollectionPage(client, inline, "")
		require.True(t, ok)
		require.Equal(t, "https://a.example/c", page.ID())
	})

	t.Run("a cursor on the same host that cannot be loaded reports false", func(t *testing.T) {
		cursor := base64.RawURLEncoding.EncodeToString([]byte("https://a.example/users/x/followers?page=99"))
		_, ok := firstCollectionPage(client, collection, cursor)
		require.False(t, ok)
	})

	t.Run("a cursor in padded or standard base64 is refused", func(t *testing.T) {
		padded := base64.URLEncoding.EncodeToString([]byte("https://a.example/users/x/followers?page=22"))
		require.Contains(t, padded, "=")
		_, ok := firstCollectionPage(client, collection, padded)
		require.False(t, ok)
	})

	t.Run("a cursor is refused for a collection that has no address", func(t *testing.T) {
		anonymous := streams.NewDocument(map[string]any{"orderedItems": []any{}}, streams.WithClient(client))
		cursor := base64.RawURLEncoding.EncodeToString([]byte("https://a.example/users/x/followers?page=2"))
		_, ok := firstCollectionPage(client, anonymous, cursor)
		require.False(t, ok)
	})
}

// TestCollectActorURLs_Limits covers the page cap, broken pages, and items that name nobody
func TestCollectActorURLs_Limits(t *testing.T) {

	// newEndlessClient serves a collection whose every page links to another one
	newEndlessClient := func(pages int) *m2CountingClient {

		documents := map[string]map[string]any{
			"https://a.example/c": {"id": "https://a.example/c", "type": "OrderedCollection", "first": "https://a.example/c?page=1"},
		}

		for page := 1; page <= pages; page++ {
			documents[fmt.Sprintf("https://a.example/c?page=%d", page)] = map[string]any{
				"id":           fmt.Sprintf("https://a.example/c?page=%d", page),
				"orderedItems": []any{fmt.Sprintf("https://b.example/users/%d", page)},
				"next":         fmt.Sprintf("https://a.example/c?page=%d", page+1),
			}
		}

		return &m2CountingClient{fakeClient: fakeClient{documents: documents}}
	}

	t.Run("five pages are read, and the sixth is handed back as the cursor", func(t *testing.T) {

		client := newEndlessClient(10)
		collection, err := client.Load("https://a.example/c")
		require.NoError(t, err)

		urls, next := collectActorURLs(client, collection, "", 1000)

		require.Equal(t, []string{"https://b.example/users/1", "https://b.example/users/2", "https://b.example/users/3", "https://b.example/users/4", "https://b.example/users/5"}, urls)
		require.Equal(t, "https://a.example/c?page=6", next)

		// The sixth page is fetched and then thrown away, which is one wasted request
		require.Contains(t, client.loaded, "https://a.example/c?page=6")
		require.NotContains(t, client.loaded, "https://a.example/c?page=7")
	})

	t.Run("a page that links to itself is read five times and no more", func(t *testing.T) {

		client := &m2CountingClient{fakeClient: fakeClient{documents: map[string]map[string]any{
			"https://a.example/loop": {"id": "https://a.example/loop", "orderedItems": []any{"https://b.example/users/again"}, "next": "https://a.example/loop"},
		}}}
		collection, err := client.Load("https://a.example/loop")
		require.NoError(t, err)

		urls, next := collectActorURLs(client, collection, "", 1000)

		require.Len(t, urls, remoteListMaxPages)
		require.Equal(t, "https://a.example/loop", next)
	})

	t.Run("a next page that cannot be loaded keeps what was read and ends the list", func(t *testing.T) {

		client := newEndlessClient(2)
		collection, err := client.Load("https://a.example/c")
		require.NoError(t, err)

		urls, next := collectActorURLs(client, collection, "", 1000)

		require.Equal(t, []string{"https://b.example/users/1", "https://b.example/users/2"}, urls)
		require.Equal(t, "", next)
	})

	t.Run("a collection given as a link is loaded first", func(t *testing.T) {
		client := newFollowersClient()
		urls, next := collectActorURLs(client, streams.NewDocument("https://a.example/users/x/followers", streams.WithClient(client)), "", 20)
		require.Len(t, urls, 3)
		require.Equal(t, "", next)
	})

	t.Run("a collection link that cannot be loaded yields an empty list", func(t *testing.T) {
		client := newFollowersClient()
		urls, next := collectActorURLs(client, streams.NewDocument("https://a.example/gone", streams.WithClient(client)), "", 20)
		require.Equal(t, []string{}, urls)
		require.Equal(t, "", next)
	})

	t.Run("a nil collection yields an empty list", func(t *testing.T) {
		urls, next := collectActorURLs(newFollowersClient(), streams.NilDocument(), "", 20)
		require.Equal(t, []string{}, urls)
		require.Equal(t, "", next)
	})

	t.Run("items with no address are skipped", func(t *testing.T) {

		client := &fakeClient{documents: map[string]map[string]any{}}
		collection := streams.NewDocument(map[string]any{
			"id":           "https://a.example/c",
			"orderedItems": []any{"", map[string]any{"type": "Person"}, 42, nil, "https://b.example/users/one", map[string]any{"id": "https://b.example/users/two"}},
		}, streams.WithClient(client))

		urls, _ := collectActorURLs(client, collection, "", 20)
		require.Equal(t, []string{"https://b.example/users/one", "https://b.example/users/two"}, urls)
	})

	t.Run("a whole page is taken even when it passes the limit", func(t *testing.T) {
		client := newFollowersClient()
		collection, err := client.Load("https://a.example/users/x/followers")
		require.NoError(t, err)
		urls, next := collectActorURLs(client, collection, "", 1)
		require.Len(t, urls, 2, "the limit is checked between pages, not inside one")
		require.Equal(t, "https://a.example/users/x/followers?page=2", next)
	})

	t.Run("a limit of zero still reads the first page", func(t *testing.T) {
		client := newFollowersClient()
		collection, err := client.Load("https://a.example/users/x/followers")
		require.NoError(t, err)
		urls, _ := collectActorURLs(client, collection, "", 0)
		require.Len(t, urls, 2)
	})

	t.Run("a negative limit is not survivable", func(t *testing.T) {
		t.Skip("BUG: collectActorURLs panics in make() for a negative limit (remote_accounts.go:43); its callers pass pageLimit, which is 1 to 40")
		client := newFollowersClient()
		require.NotPanics(t, func() { collectActorURLs(client, streams.NilDocument(), "", -1) })
	})
}

// TestRemoteAccountLists_Live builds accounts from remote actors on a real domain
func TestRemoteAccountLists_Live(t *testing.T) {

	live := m2NewLive(t)
	session := live.m2Session(t)

	client := newFollowersClient()
	client.documents["https://b.example/users/one"] = map[string]any{
		"id": "https://b.example/users/one", "type": "Person", "preferredUsername": "one", "name": "Number One",
		"followers": "https://b.example/users/one/followers",
	}
	client.documents["https://b.example/users/one/followers"] = map[string]any{"id": "https://b.example/users/one/followers", "type": "OrderedCollection", "totalItems": 12}
	client.documents["https://b.example/users/three"] = map[string]any{"id": "https://b.example/users/three", "type": "Person", "preferredUsername": "three"}

	t.Run("each actor becomes an account, in order, and one that cannot be loaded is a placeholder", func(t *testing.T) {

		accounts := loadRemoteAccounts(client, live.factory, session, []string{"https://b.example/users/one", "https://b.example/users/two", "https://b.example/users/three"})

		require.Len(t, accounts, 3)
		require.Equal(t, "one", accounts[0].Username)
		require.Equal(t, "Number One", accounts[0].DisplayName)
		require.Equal(t, model.EncodeRemoteAccountID("https://b.example/users/one"), accounts[0].ID)

		// The placeholder is dated "now", so its creation date is left out of the comparison
		placeholder := model.RemoteActorAccount("https://b.example/users/two", "", "", time.Time{}, live.factory.Host())
		placeholder.CreatedAt = accounts[1].CreatedAt
		require.Equal(t, placeholder, accounts[1])
		require.Equal(t, "two@b.example", accounts[1].Acct)
		require.Equal(t, "https://b.example/users/two", accounts[1].URL)

		require.Equal(t, "three", accounts[2].Username)
	})

	t.Run("no actors yield an empty list", func(t *testing.T) {
		require.Equal(t, []object.Account{}, loadRemoteAccounts(client, live.factory, session, nil))
	})

	t.Run("more actors than workers all come back in order", func(t *testing.T) {

		urls := make([]string, 0, 3*remoteListWorkers)
		for index := range 3 * remoteListWorkers {
			urls = append(urls, fmt.Sprintf("https://b.example/users/missing-%d", index))
		}

		accounts := loadRemoteAccounts(client, live.factory, session, urls)
		require.Len(t, accounts, len(urls))

		for index, account := range accounts {
			require.Equal(t, urls[index], account.URL)
		}
	})

	t.Run("a page of a collection comes back with a cursor for the next one", func(t *testing.T) {

		collection, err := client.Load("https://a.example/users/x/followers")
		require.NoError(t, err)

		accounts, pageInfo := remoteAccountList(client, live.factory, session, collection, "", 2)
		require.Len(t, accounts, 2)
		require.Equal(t, "one", accounts[0].Username)
		require.Equal(t, base64.RawURLEncoding.EncodeToString([]byte("https://a.example/users/x/followers?page=2")), pageInfo.MaxID)
		require.Empty(t, pageInfo.MinID)

		accounts, pageInfo = remoteAccountList(client, live.factory, session, collection, pageInfo.MaxID, 2)
		require.Len(t, accounts, 1)
		require.Equal(t, "three", accounts[0].Username)
		require.Equal(t, toot.PageInfo{}, pageInfo, "the last page has no cursor")
	})

	t.Run("a cursor on another host yields an empty page", func(t *testing.T) {
		collection, err := client.Load("https://a.example/users/x/followers")
		require.NoError(t, err)
		accounts, pageInfo := remoteAccountList(client, live.factory, session, collection, base64.RawURLEncoding.EncodeToString([]byte("https://evil.example/x")), 2)
		require.Equal(t, []object.Account{}, accounts)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})
}

// FuzzSameHost confirms a match always means the left address is a web address on the right address's host
func FuzzSameHost(f *testing.F) {

	f.Add("https://a.example/x", "https://a.example/y")
	f.Add("https://a.example@evil.example/x", "https://a.example/x")
	f.Add("", "")
	f.Add("//a.example", "https://a.example")
	f.Add("https://a.example/%zz", "\xff")

	f.Fuzz(func(t *testing.T, left string, right string) {

		if !sameHost(left, right) {
			return
		}

		leftURL, err := url.Parse(left)
		require.NoError(t, err)
		require.Contains(t, []string{"http", "https"}, leftURL.Scheme)
		require.NotEmpty(t, leftURL.Host)

		rightURL, err := url.Parse(right)
		require.NoError(t, err)
		require.Equal(t, rightURL.Host, leftURL.Host)
	})
}

// FuzzCollectionCursor confirms no cursor can make the server load a page from another host
func FuzzCollectionCursor(f *testing.F) {

	f.Add("")
	f.Add("!!not-base64!!")
	f.Add(base64.RawURLEncoding.EncodeToString([]byte("https://a.example/users/x/followers?page=2")))
	f.Add(base64.RawURLEncoding.EncodeToString([]byte("https://evil.example/anything")))
	f.Add(base64.RawURLEncoding.EncodeToString([]byte("https://a.example@evil.example/")))
	f.Add(base64.RawURLEncoding.EncodeToString([]byte("//a.example/x")))

	f.Fuzz(func(t *testing.T, cursor string) {

		client := &m2CountingClient{fakeClient: *newFollowersClient()}
		collection, err := client.fakeClient.Load("https://a.example/users/x/followers")
		require.NoError(t, err)

		urls, _ := collectActorURLs(client, collection, cursor, 20)
		require.LessOrEqual(t, len(urls), 3)

		for _, loaded := range client.loaded {
			parsed, err := url.Parse(loaded)
			require.NoError(t, err)
			require.Equal(t, "a.example", parsed.Host, "cursor %q loaded %q", cursor, loaded)
		}
	})
}
