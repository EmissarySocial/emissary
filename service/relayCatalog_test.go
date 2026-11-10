package service

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/dataset"
	"github.com/stretchr/testify/require"
)

// relayCatalogFixture is a catalog file with two usable relays, listed out of site order, and
// four that must be dropped
const relayCatalogFixture = `{
	"updated": "2026-11-05",
	"relays": [
		{"inbox": "https://small.example/inbox", "software": "aoderelay", "sites": 3, "policy": "open", "focus": ""},
		{"inbox": "http://plain.example/inbox", "software": "aoderelay", "sites": 900, "policy": "open", "focus": ""},
		{"inbox": "https://large.example/inbox", "software": "activity-relay", "sites": 700, "policy": "approval", "location": "Canada", "focus": "general"},
		{"inbox": "https://user:secret@credentials.example/inbox", "software": "aoderelay", "sites": 800, "policy": "open", "focus": ""},
		{"inbox": "not a url", "software": "aoderelay", "sites": 600, "policy": "open", "focus": ""},
		{"inbox": "https://large.example/inbox", "software": "duplicate", "sites": 5000, "policy": "open", "focus": ""}
	]
}`

// newRelayCatalogServer returns a test server that answers every request with the handler,
// as GitHub does, with a text/plain content type
func newRelayCatalogServer(t *testing.T, handler func(http.ResponseWriter, *http.Request)) *httptest.Server {

	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(handler))
	t.Cleanup(server.Close)

	return server
}

// serveRelayCatalog returns a handler that serves the body as GitHub serves a raw file
func serveRelayCatalog(body string) func(http.ResponseWriter, *http.Request) {

	return func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = response.Write([]byte(body)) // The test fails on the body it receives, not here
	}
}

// serveRelayCatalogStatus returns a handler that answers with the HTTP status and no catalog
func serveRelayCatalogStatus(status int) func(http.ResponseWriter, *http.Request) {

	return func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(status)
	}
}

// newTestRelayCatalog returns a catalog that loads from the test server and starts with the seed
func newTestRelayCatalog(server *httptest.Server, seed ...model.RelayCatalogEntry) *RelayCatalog {
	return NewRelayCatalog(server.URL, "2026-11-02", seed, WithRelayCatalogPrivateIPs())
}

// inboxes returns the inbox of every entry, in order
func inboxes(entries []model.RelayCatalogEntry) []string {

	result := make([]string, 0, len(entries))

	for _, entry := range entries {
		result = append(result, entry.Inbox)
	}

	return result
}

// TestRelayCatalog_StartsWithTheSeed confirms that the catalog offers the built-in list before any load
func TestRelayCatalog_StartsWithTheSeed(t *testing.T) {

	catalog := NewRelayCatalog("https://unused.example/relays.json", "2026-11-02", []model.RelayCatalogEntry{
		{Inbox: "https://small.example/inbox", Sites: 3},
		{Inbox: "https://large.example/inbox", Sites: 700},
		{Inbox: "ftp://wrong.example/inbox", Sites: 900},
	})

	snapshot := catalog.Snapshot()

	require.True(t, snapshot.IsBuiltIn())
	require.Equal(t, "2026-11-02", snapshot.Updated)
	require.Equal(t, []string{"https://large.example/inbox", "https://small.example/inbox"}, inboxes(snapshot.Entries))
	require.Empty(t, snapshot.Error)
}

// TestRelayCatalog_ShippedDatasetIsClean confirms that every relay Emissary ships passes the catalog's own rules
func TestRelayCatalog_ShippedDatasetIsClean(t *testing.T) {

	seed := dataset.Relays()
	catalog := NewRelayCatalog(RelayCatalogURL, dataset.RelaysUpdated, seed)

	// Cleaning keeps every entry in the order it ships, so the dataset needs no cleaning
	require.Equal(t, seed, catalog.Snapshot().Entries)
	require.Len(t, seed, 57)
}

// TestRelayCatalog_ReloadPublishesTheFile loads a file served the way GitHub serves it
func TestRelayCatalog_ReloadPublishesTheFile(t *testing.T) {

	server := newRelayCatalogServer(t, serveRelayCatalog(relayCatalogFixture))
	catalog := newTestRelayCatalog(server, model.RelayCatalogEntry{Inbox: "https://seed.example/inbox", Sites: 1})

	before := time.Now().Unix()
	require.NoError(t, catalog.Reload())

	snapshot := catalog.Snapshot()

	// RULE: malformed, non-https, credentialed, and duplicate entries are dropped, and the rest ranked by sites
	require.Equal(t, []string{"https://large.example/inbox", "https://small.example/inbox"}, inboxes(snapshot.Entries))
	require.Equal(t, "activity-relay", snapshot.Entries[0].Software)
	require.Equal(t, model.RelayPolicyApproval, snapshot.Entries[0].Policy)
	require.Equal(t, "Canada", snapshot.Entries[0].Location)
	require.Equal(t, "general", snapshot.Entries[0].Focus)
	require.Equal(t, "2026-11-05", snapshot.Updated)
	require.GreaterOrEqual(t, snapshot.LoadDate, before)
	require.False(t, snapshot.IsBuiltIn())
	require.Empty(t, snapshot.Error)
}

// TestRelayCatalog_FailedReloadKeepsTheLastCopy confirms that no failure empties the picklist
func TestRelayCatalog_FailedReloadKeepsTheLastCopy(t *testing.T) {

	table := []struct {
		name    string
		handler func(http.ResponseWriter, *http.Request)
		message string
	}{
		{"server error", serveRelayCatalogStatus(http.StatusInternalServerError), "The relay catalog server answered HTTP 500."},
		{"not found", serveRelayCatalogStatus(http.StatusNotFound), "The relay catalog server answered HTTP 404."},
		{"bad JSON", serveRelayCatalog(`{"relays": [`), "The relay catalog is not valid JSON."},
		{"wrong shape", serveRelayCatalog(`{"relays": {"inbox": "https://a.example/inbox"}}`), "The relay catalog is not valid JSON."},
		{"oversized", serveRelayCatalog(`{"relays": [], "padding": "` + strings.Repeat("x", relayCatalogMaxSize) + `"}`), "The relay catalog could not be downloaded."},
	}

	for _, test := range table {
		t.Run(test.name, func(t *testing.T) {

			// Load a good copy first
			good := newRelayCatalogServer(t, serveRelayCatalog(relayCatalogFixture))
			catalog := newTestRelayCatalog(good)
			require.NoError(t, catalog.Reload())
			loaded := catalog.Snapshot()

			// Then point the same catalog at a server that fails
			bad := newRelayCatalogServer(t, test.handler)
			catalog.catalogURL = bad.URL

			require.Error(t, catalog.Reload())

			snapshot := catalog.Snapshot()
			require.Equal(t, loaded.Entries, snapshot.Entries)
			require.Equal(t, loaded.LoadDate, snapshot.LoadDate)
			require.Equal(t, test.message, snapshot.Error)

			// A good load afterwards clears the error
			catalog.catalogURL = good.URL
			require.NoError(t, catalog.Reload())
			require.Empty(t, catalog.Snapshot().Error)
		})
	}
}

// TestRelayCatalog_FailedFirstLoadKeepsTheSeed confirms that the built-in list survives a missing file
func TestRelayCatalog_FailedFirstLoadKeepsTheSeed(t *testing.T) {

	server := newRelayCatalogServer(t, serveRelayCatalogStatus(http.StatusNotFound))
	catalog := newTestRelayCatalog(server, model.RelayCatalogEntry{Inbox: "https://seed.example/inbox", Sites: 1})

	require.Error(t, catalog.Reload())

	snapshot := catalog.Snapshot()
	require.True(t, snapshot.IsBuiltIn())
	require.Equal(t, []string{"https://seed.example/inbox"}, inboxes(snapshot.Entries))
	require.NotEmpty(t, snapshot.Error)
}

// TestRelayCatalog_EmptyCatalog confirms that a catalog with no seed and no file offers nothing, without failing
func TestRelayCatalog_EmptyCatalog(t *testing.T) {

	catalog := NewRelayCatalog("https://unused.example/relays.json", "", nil)

	require.Equal(t, 0, catalog.Snapshot().Count())
	require.NotNil(t, catalog.Snapshot().Entries)
}

// TestRelayCatalog_PrivateAddressIsRefused confirms that production loads refuse a private address
func TestRelayCatalog_PrivateAddressIsRefused(t *testing.T) {

	var requests atomic.Int64

	server := newRelayCatalogServer(t, func(response http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		serveRelayCatalog(relayCatalogFixture)(response, request)
	})

	catalog := NewRelayCatalog(server.URL, "", nil)

	require.Error(t, catalog.Reload())
	require.Equal(t, int64(0), requests.Load())
}

// TestRelayCatalog_ConcurrentReloadsShareOneFetch confirms that owners pressing Reload at once make one request
func TestRelayCatalog_ConcurrentReloadsShareOneFetch(t *testing.T) {

	const callers = 8

	var requests atomic.Int64
	arrived := make(chan struct{})
	release := make(chan struct{})

	// The server holds the first request open until every caller is waiting on it
	server := newRelayCatalogServer(t, func(response http.ResponseWriter, request *http.Request) {
		if requests.Add(1) == 1 {
			close(arrived)
		}
		<-release
		serveRelayCatalog(relayCatalogFixture)(response, request)
	})

	catalog := newTestRelayCatalog(server)
	results := make(chan error, callers)

	var started sync.WaitGroup
	started.Add(callers)

	for range callers {
		go func() {
			started.Done()
			results <- catalog.Reload()
		}()
	}

	// Every caller has started, and one is holding the fetch open; give the rest time to join it
	<-arrived
	started.Wait()
	time.Sleep(100 * time.Millisecond)
	close(release)

	for range callers {
		require.NoError(t, <-results)
	}

	require.Equal(t, int64(1), requests.Load(), "concurrent reloads must share one fetch")
	require.Equal(t, 2, catalog.Snapshot().Count())

	// A reload after the shared one finishes fetches again
	require.NoError(t, catalog.Reload())
	require.Equal(t, int64(2), requests.Load())
}

// TestRelayCatalog_SnapshotsAreNeverChanged confirms that a reload replaces the copy readers hold, rather than writing into it
func TestRelayCatalog_SnapshotsAreNeverChanged(t *testing.T) {

	server := newRelayCatalogServer(t, serveRelayCatalog(relayCatalogFixture))
	catalog := newTestRelayCatalog(server, model.RelayCatalogEntry{Inbox: "https://seed.example/inbox", Sites: 1})

	held := catalog.Snapshot()
	heldFirst := held.Entries[0]

	require.NoError(t, catalog.Reload())

	require.Equal(t, heldFirst, held.Entries[0])
	require.Len(t, held.Entries, 1)
	require.Len(t, catalog.Snapshot().Entries, 2)
}

// TestRelayCatalog_ReadsDuringReloadsAreSafe reads the catalog while it reloads, for the race detector
func TestRelayCatalog_ReadsDuringReloadsAreSafe(t *testing.T) {

	server := newRelayCatalogServer(t, serveRelayCatalog(relayCatalogFixture))
	catalog := newTestRelayCatalog(server)

	var wg sync.WaitGroup

	for range 4 {
		wg.Add(2)

		go func() {
			defer wg.Done()
			_ = catalog.Reload() // Every load succeeds; the race detector is what this test asks
		}()

		go func() {
			defer wg.Done()
			for _, entry := range catalog.Snapshot().Entries {
				_ = entry.Host() // Reading every field is the point
			}
		}()
	}

	wg.Wait()
}

// TestCleanRelayCatalog_Policies confirms that an unknown policy is never shown as something it is not
func TestCleanRelayCatalog_Policies(t *testing.T) {

	entries := cleanRelayCatalog([]model.RelayCatalogEntry{
		{Inbox: "https://a.example/inbox", Policy: model.RelayPolicyOpen, Sites: 4},
		{Inbox: "https://b.example/inbox", Policy: model.RelayPolicyApproval, Sites: 3},
		{Inbox: "https://c.example/inbox", Policy: model.RelayPolicyAllowlist, Sites: 2},
		{Inbox: "https://d.example/inbox", Policy: "invite-only", Sites: 1},
		{Inbox: "https://e.example/inbox", Policy: "", Sites: -5},
	})

	require.Equal(t, model.RelayPolicyOpen, entries[0].Policy)
	require.Equal(t, model.RelayPolicyApproval, entries[1].Policy)
	require.Equal(t, model.RelayPolicyAllowlist, entries[2].Policy)
	require.Equal(t, model.RelayPolicyUnknown, entries[3].Policy)
	require.Equal(t, model.RelayPolicyUnknown, entries[4].Policy)
	require.Equal(t, 0, entries[4].Sites, "a negative count is not a count")
}

// TestCleanRelayCatalog_TrimsInboxes confirms that stray whitespace does not drop or duplicate a relay
func TestCleanRelayCatalog_TrimsInboxes(t *testing.T) {

	entries := cleanRelayCatalog([]model.RelayCatalogEntry{
		{Inbox: "  https://a.example/inbox\n", Sites: 2},
		{Inbox: "https://a.example/inbox", Sites: 1},
	})

	require.Equal(t, []string{"https://a.example/inbox"}, inboxes(entries))
}

// TestIsRelayInboxURL pins which inbox URLs a relay may have
func TestIsRelayInboxURL(t *testing.T) {

	table := map[string]bool{
		"https://relay.example/inbox":                        true,
		"https://relay.example:8443/inbox":                   true,
		"https://relay.example":                              true,
		"https://relay.example/actor/inbox/":                 true,
		"":                                                   false,
		"relay.example/inbox":                                false,
		"http://relay.example/inbox":                         false,
		"HTTPS://relay.example/inbox":                        true,
		"ftp://relay.example/inbox":                          false,
		"https:///inbox":                                     false,
		"https:relay.example/inbox":                          false,
		"https://user@relay.example/inbox":                   false,
		"https://user:secret@relay.example/inbox":            false,
		"https://relay.example/inbox?token=1":                false,
		"https://relay.example/inbox?":                       false,
		"https://relay.example/inbox#fragment":               false,
		"https://relay.example/\x00inbox":                    false,
		"https://relay.example/" + strings.Repeat("a", 1024): false,
	}

	for value, expected := range table {
		require.Equal(t, expected, isRelayInboxURL(value), "%q", value)
	}
}

// FuzzIsRelayInboxURL confirms that an accepted inbox is always an https URL with a host and nothing extra
func FuzzIsRelayInboxURL(f *testing.F) {

	f.Add("https://relay.example/inbox")
	f.Add("https://user@relay.example/inbox")
	f.Add("https://relay.example/inbox?x#y")
	f.Add("http://relay.example")
	f.Add("https:relay.example")
	f.Add("\xff\xfe")

	f.Fuzz(func(t *testing.T, value string) {

		if !isRelayInboxURL(value) {
			return
		}

		parsed, err := url.Parse(value)
		require.NoError(t, err)
		require.Equal(t, "https", parsed.Scheme)
		require.NotEmpty(t, parsed.Hostname())
		require.Nil(t, parsed.User)
		require.Empty(t, parsed.RawQuery)
		require.Empty(t, parsed.Fragment)
		require.LessOrEqual(t, len(value), relayInboxMaxLength)
	})
}
