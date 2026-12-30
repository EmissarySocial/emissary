package consumer

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/mongo"
)

// newCrawlFixture returns a local domain with its own database, whose queue has the provided options
func newCrawlFixture(t *testing.T, options ...queue.Option) (deleteFixture, *hndServer) {

	t.Helper()

	common := hndNewDatabase(t)
	server := hndNewServer(t, "localhost")
	server.commonDatabase = func() *mongo.Database { return common }

	if len(options) > 0 {
		server.queue = queue.New(append(options, queue.WithConsumers(New(server)))...)
		t.Cleanup(server.queue.Stop)
	}

	// A local hostname lets the domain fetch from a test server on this machine
	domain := config.Domain{Hostname: "localhost", ConnectString: hndMongoURI, DatabaseName: hndNewDatabase(t).Name()}
	factory, err := service.NewFactory(server, domain, "", nil, nil, nil, nil, nil, afero.NewMemMapFs(), afero.NewMemMapFs(), afero.NewMemMapFs(), nil, nil)
	require.NoError(t, err)
	t.Cleanup(factory.Close)

	server.factory = factory
	return deleteFixture{factory: factory}, server
}

// newReplyServer returns the URL of a server where children lists the paths of the replies to
// the post at a path. The path "/broken" always answers with a server error.
func newReplyServer(t *testing.T, children func(path string) []string) string {

	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {

		if request.URL.Path == "/broken" {
			writer.WriteHeader(http.StatusInternalServerError)
			return
		}

		base := "http://" + request.Host
		document := mapof.Any{"@context": "https://www.w3.org/ns/activitystreams", "id": base + request.URL.Path}

		if path, isReplies := strings.CutSuffix(request.URL.Path, "/replies"); isReplies {

			// Serve the replies to a post
			items := make([]string, 0)
			for _, child := range children(path) {
				items = append(items, base+child)
			}

			document["type"] = "Collection"
			document["items"] = items

		} else {

			// Serve the post itself
			document["type"] = "Note"
			document["attributedTo"] = base + "/users/alice"
			document["content"] = "Hello"
			document["replies"] = base + request.URL.Path + "/replies"
		}

		writer.Header().Set("Content-Type", "application/activity+json")
		_ = json.NewEncoder(writer).Encode(document) // The client reports a short response
	}))

	t.Cleanup(server.Close)
	return server.URL
}

// TestCrawlDownReplyTree_StoredReplyFollowsNothing confirms that a task stored for one reply by an
// older version loads that reply, and starts nothing else
func TestCrawlDownReplyTree_StoredReplyFollowsNothing(t *testing.T) {

	fixture, server := newCrawlFixture(t)
	remote := newReplyServer(t, func(path string) []string { return []string{path + "-1", path + "-2"} })

	result := CrawlDownReplyTree(fixture.factory, mapof.Any{"hostname": "localhost", "url": remote + "/notes/1", "depth": 1})

	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.True(t, fixture.isCached(t, remote+"/notes/1"))
	require.Empty(t, server.recorder.names(), "one reply must not queue the replies below it")
}

// TestCrawlUpReplyTree_CrawlsTheWholeThread runs both crawls through a real queue, and confirms that
// every reply is cached and that no task is queued for each reply
func TestCrawlUpReplyTree_CrawlsTheWholeThread(t *testing.T) {

	fixture, server := newCrawlFixture(t, queue.WithWorkerCount(4))

	// The top post has two replies, and the second has one of its own
	thread := map[string][]string{
		"/notes/top": {"/notes/1", "/notes/2"},
		"/notes/2":   {"/notes/3"},
	}

	remote := newReplyServer(t, func(path string) []string { return thread[path] })

	server.queue.Start()
	require.NoError(t, server.queue.Publish(queue.NewTask("CrawlUpReplyTree", mapof.Any{"hostname": "localhost", "url": remote + "/notes/top"})))

	require.Eventually(t, func() bool {
		return fixture.isCached(t, remote+"/notes/3")
	}, 20*time.Second, 100*time.Millisecond)

	require.True(t, fixture.isCached(t, remote+"/notes/1"))
	require.True(t, fixture.isCached(t, remote+"/notes/2"))
}

// TestCrawlDownReplyTree_QueuesNoTaskPerReply confirms that a post with many replies stays one task,
// which hands its unfinished replies to its own next run
func TestCrawlDownReplyTree_QueuesNoTaskPerReply(t *testing.T) {

	fixture, server := newCrawlFixture(t)

	// The first reply answers with a server error, so the crawl has something left to do
	remote := newReplyServer(t, func(path string) []string {
		if path == "/notes/1" {
			return []string{"/broken", "/notes/2", "/notes/3"}
		}
		return nil
	})

	args := mapof.Any{"hostname": "localhost", "url": remote + "/notes/1", "force": true}
	result := CrawlDownReplyTree(fixture.factory, args)

	require.Equal(t, queue.ResultStatusRequeue, result.Status)
	require.NoError(t, result.Error)
	require.Equal(t, crawlRetryDelay, result.Delay)
	require.Empty(t, server.recorder.names(), "no task is queued for a reply")
	require.True(t, fixture.isCached(t, remote+"/notes/2"))
	require.True(t, fixture.isCached(t, remote+"/notes/3"))

	// The next run is described by the arguments alone
	require.False(t, args.GetBool("force"))
	require.Equal(t, []string{remote + "/broken"}, args.GetSliceOfString("pending"))
	require.Equal(t, 3, args.GetInt("taken"))
	require.Equal(t, 1, args.GetInt("pauses"))
}
