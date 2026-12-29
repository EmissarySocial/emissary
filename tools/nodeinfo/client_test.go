package nodeinfo

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/benpate/remote"
	"github.com/benpate/remote/options"
	"github.com/stretchr/testify/require"
)

// request records the path and deadline of one request that a Client sent
type request struct {
	path     string
	deadline time.Time
}

// testServer is a loopback server that publishes NodeInfo documents
type testServer struct {
	url       string
	links     []Link            // links published at /.well-known/nodeinfo
	documents map[string]string // JSON published at each other path
}

// newTestServer starts a loopback server that has no links or documents yet
func newTestServer(t *testing.T) *testServer {
	t.Helper()

	result := &testServer{documents: map[string]string{}}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {

		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/.well-known/nodeinfo" {
			_ = json.NewEncoder(w).Encode(Wellknown{Links: result.links})
			return
		}

		document, exists := result.documents[r.URL.Path]

		if !exists {
			http.NotFound(w, r)
			return
		}

		_, _ = w.Write([]byte(document))
	}))

	t.Cleanup(server.Close)
	result.url = server.URL
	return result
}

// addLink publishes a link to the provided path on this server
func (server *testServer) addLink(relation string, path string) {
	server.links = append(server.links, Link{Rel: relation, Href: server.url + path})
}

// newTestClient returns a Client that can reach a loopback server, and the list of requests it sends
func newTestClient() (Client, *[]request) {

	requests := make([]request, 0)

	client := NewClient(remote.Option{
		BeforeRequest: func(transaction *remote.Transaction) error {
			transaction.AllowPrivateIPs(true)
			return nil
		},
		ModifyRequest: func(_ *remote.Transaction, httpRequest *http.Request) (*http.Response, error) {
			deadline, _ := httpRequest.Context().Deadline()
			requests = append(requests, request{path: httpRequest.URL.Path, deadline: deadline})
			return nil, nil
		},
	})

	return client, &requests
}

// paths returns the path of each request, in order
func paths(requests []request) []string {

	result := make([]string, 0, len(requests))

	for _, request := range requests {
		result = append(result, request.path)
	}

	return result
}

// mastodon20 and forgejo21 are representative documents for each schema version
const mastodon20 = `{"version":"2.0","software":{"name":"mastodon","version":"4.5.0"},"protocols":["activitypub"],"services":{"outbound":[],"inbound":[]},"usage":{"users":{"total":10,"activeMonth":5,"activeHalfyear":7},"localPosts":100},"openRegistrations":false,"metadata":{"nodeName":"Example"}}`
const forgejo21 = `{"version":"2.1","software":{"name":"forgejo","version":"12.0.0","repository":"https://codeberg.org/forgejo/forgejo.git","homepage":"https://forgejo.org/"},"protocols":["activitypub"],"services":{"inbound":[],"outbound":["rss2.0"]},"openRegistrations":true,"usage":{"users":{"total":10}},"metadata":{}}`

// TestLoad verifies that a server which publishes a single version resolves
func TestLoad(t *testing.T) {

	server := newTestServer(t)
	server.addLink(RelationVersion20, "/nodeinfo/2.0")
	server.documents["/nodeinfo/2.0"] = mastodon20

	client, requests := newTestClient()
	info, err := client.Load(server.url)

	require.NoError(t, err)
	require.Equal(t, "mastodon", info.Software.Name)
	require.Equal(t, []string{"/.well-known/nodeinfo", "/nodeinfo/2.0"}, paths(*requests))
}

// TestLoad_NewestFirst verifies that 2.1 is preferred to 2.0, whatever order they are published in
func TestLoad_NewestFirst(t *testing.T) {

	server := newTestServer(t)
	server.addLink(RelationVersion20, "/nodeinfo/2.0")
	server.addLink(RelationVersion21, "/nodeinfo/2.1")
	server.documents["/nodeinfo/2.0"] = mastodon20
	server.documents["/nodeinfo/2.1"] = forgejo21

	client, requests := newTestClient()
	info, err := client.Load(server.url)

	require.NoError(t, err)
	require.Equal(t, "2.1", info.Version)
	require.Equal(t, "forgejo", info.Software.Name)
	require.Equal(t, "https://forgejo.org/", info.Software.Homepage)
	require.Equal(t, []string{"/.well-known/nodeinfo", "/nodeinfo/2.1"}, paths(*requests))
}

// TestLoad_FallsBackToOlderVersion verifies that 2.0 is used when 2.1 is broken
func TestLoad_FallsBackToOlderVersion(t *testing.T) {

	server := newTestServer(t)
	server.addLink(RelationVersion21, "/nodeinfo/2.1")
	server.addLink(RelationVersion20, "/nodeinfo/2.0")
	server.documents["/nodeinfo/2.0"] = mastodon20

	client, _ := newTestClient()
	info, err := client.Load(server.url)

	require.NoError(t, err)
	require.Equal(t, "mastodon", info.Software.Name)
}

// TestLoad_NoLinks verifies that a server with no usable links is an error
func TestLoad_NoLinks(t *testing.T) {

	server := newTestServer(t)
	server.links = []Link{{Rel: RelationVersion20, Href: ""}, {Rel: "https://example.com/other", Href: server.url + "/other"}}

	client, requests := newTestClient()
	_, err := client.Load(server.url)

	require.Error(t, err)
	require.Equal(t, []string{"/.well-known/nodeinfo"}, paths(*requests))
}

// TestLoad_FollowsFewLinks verifies that a document full of links cannot cause a flood of requests
func TestLoad_FollowsFewLinks(t *testing.T) {

	// Every link names the same version
	t.Run("SameVersion", func(t *testing.T) {

		server := newTestServer(t)
		for index := range 200 {
			server.addLink(RelationVersion20, "/missing/"+strconv.Itoa(index))
		}

		client, requests := newTestClient()
		_, err := client.Load(server.url)

		require.Error(t, err)
		require.Equal(t, []string{"/.well-known/nodeinfo", "/missing/0"}, paths(*requests))
	})

	// Every link names a different version
	t.Run("InventedVersions", func(t *testing.T) {

		server := newTestServer(t)
		for index := range 200 {
			server.addLink(RelationPrefix+strconv.Itoa(index), "/missing/"+strconv.Itoa(index))
		}

		client, requests := newTestClient()
		_, err := client.Load(server.url)

		require.Error(t, err)
		require.Len(t, *requests, 5, "one discovery document, plus at most four links")
	})
}

// TestLoad_ResponseSize verifies that an oversized document is refused at either step
func TestLoad_ResponseSize(t *testing.T) {

	// document returns valid NodeInfo that is padded to at least the provided size
	document := func(size int) string {
		return strings.Replace(mastodon20, `"Example"`, `"`+strings.Repeat("x", size)+`"`, 1)
	}

	t.Run("LargeDocument", func(t *testing.T) {
		server := newTestServer(t)
		server.addLink(RelationVersion20, "/nodeinfo/2.0")
		server.documents["/nodeinfo/2.0"] = document(100_000)

		client, _ := newTestClient()
		info, err := client.Load(server.url)

		require.NoError(t, err)
		require.Equal(t, "mastodon", info.Software.Name)
	})

	t.Run("EnormousDocument", func(t *testing.T) {
		server := newTestServer(t)
		server.addLink(RelationVersion20, "/nodeinfo/2.0")
		server.documents["/nodeinfo/2.0"] = document(300_000)

		client, _ := newTestClient()
		_, err := client.Load(server.url)
		require.Error(t, err)
	})

	t.Run("EnormousDiscovery", func(t *testing.T) {
		server := newTestServer(t)
		server.addLink(RelationVersion20, "/nodeinfo/2.0")
		server.links = append(server.links, Link{Rel: "other", Href: strings.Repeat("x", 300_000)})
		server.documents["/nodeinfo/2.0"] = mastodon20

		client, _ := newTestClient()
		_, err := client.Load(server.url)
		require.Error(t, err)
	})
}

// TestLoad_Deadline verifies that all of the requests in one Load share a single, short deadline
func TestLoad_Deadline(t *testing.T) {

	server := newTestServer(t)
	server.addLink(RelationVersion21, "/nodeinfo/2.1")
	server.addLink(RelationVersion20, "/nodeinfo/2.0")
	server.documents["/nodeinfo/2.0"] = mastodon20

	client, requests := newTestClient()
	latest := time.Now().Add(15 * time.Second)
	_, err := client.Load(server.url)

	require.NoError(t, err)
	require.Len(t, *requests, 3)

	for _, request := range *requests {
		require.True(t, request.deadline.Equal((*requests)[0].deadline), "each request has its own deadline")
		require.True(t, request.deadline.Before(latest), "the deadline is too far away")
	}
}

// TestLoad_CallerDeadline verifies that a context supplied by the caller replaces the Client's own
func TestLoad_CallerDeadline(t *testing.T) {

	server := newTestServer(t)
	server.addLink(RelationVersion20, "/nodeinfo/2.0")
	server.documents["/nodeinfo/2.0"] = mastodon20

	client, requests := newTestClient()
	client.With(options.WithContext(t.Context()))
	_, err := client.Load(server.url)

	require.NoError(t, err)
	require.Len(t, *requests, 2)
	require.True(t, (*requests)[0].deadline.IsZero(), "the caller's context has no deadline")
}
