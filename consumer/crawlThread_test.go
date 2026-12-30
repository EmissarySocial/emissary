package consumer

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// threadClient is a streams.Client that serves a thread, and marks a post it has served before as cached
type threadClient struct {
	replies  func(url string) []string // lists the replies to the post at a URL
	failures map[string][]error        // errors to answer a URL with, one for each request, before it succeeds
	posts    map[string]int            // counts the requests for each post that the cache did not answer
	requests int                       // counts every request that the cache did not answer
}

// newThreadClient returns a client whose posts have the replies that a function gives them
func newThreadClient(replies func(url string) []string) *threadClient {
	return &threadClient{replies: replies, failures: make(map[string][]error), posts: make(map[string]int)}
}

// SetRootClient implements the streams.Client interface. The stub ignores the root client.
func (client *threadClient) SetRootClient(streams.Client) {}

// Load implements the streams.Client interface, serving a post or its collection of replies
func (client *threadClient) Load(url string, _ ...any) (streams.Document, error) {

	client.requests++

	if failures := client.failures[url]; len(failures) > 0 {
		client.failures[url] = failures[1:]
		return streams.NilDocument(), failures[0]
	}

	// Serve the replies to a post
	if post, isReplies := strings.CutSuffix(url, "/replies"); isReplies {
		items := make(sliceof.Any, 0)
		for _, reply := range client.replies(post) {
			items = append(items, reply)
		}
		return streams.NewDocument(mapof.Any{"id": url, "type": vocab.CoreTypeCollection, "items": items}, streams.WithClient(client)), nil
	}

	// Serve the post itself, from the cache after the first time
	document := mapof.Any{"id": url, "type": vocab.ObjectTypeNote, "replies": url + "/replies"}

	if client.posts[url] > 0 {
		client.requests--
		header := http.Header{ascache.HeaderHannibalCache: []string{"true"}}
		return streams.NewDocument(document, streams.WithClient(client), streams.WithHTTPHeader(header)), nil
	}

	client.posts[url]++
	return streams.NewDocument(document, streams.WithClient(client)), nil
}

// Save implements the streams.Client interface. The stub discards all writes.
func (client *threadClient) Save(streams.Document) error { return nil }

// Delete implements the streams.Client interface. The stub discards all deletes.
func (client *threadClient) Delete(string) error { return nil }

// threadRoot is the post at the top of each thread in these tests
const threadRoot = "https://remote.social/notes/root"

// crawlThread runs a crawl from the top of a thread to its end, storing its arguments as BSON between
// runs as the queue does. It returns the delay that each run asked for.
func crawlThread(t *testing.T, client streams.Client) []time.Duration {

	t.Helper()

	args := mapof.Any{"hostname": "example.com", "url": threadRoot, "force": true}
	delays := make([]time.Duration, 0)

	for range 100 {

		require.True(t, ownsReplyCrawl(args))
		crawl := newReplyCrawl(client, args)
		delay, isFinished := crawl.run()

		if isFinished {
			return delays
		}

		delays = append(delays, delay)
		crawl.writeArgs(args)

		encoded, err := bson.Marshal(args)
		require.NoError(t, err)

		args = mapof.NewAny()
		require.NoError(t, bson.Unmarshal(encoded, &args))
	}

	t.Fatal("the crawl never ended")
	return nil
}

// TestReplyCrawl_HostileServer confirms that a server which invents replies without end is sent a
// limited number of requests, however many replies each of its posts claims
func TestReplyCrawl_HostileServer(t *testing.T) {

	for _, width := range []int{1, 2, 40, 499, 500, 501, 5000} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {

			client := newThreadClient(func(url string) []string {
				result := make([]string, 0, width)
				for index := range width {
					result = append(result, url+"-"+strconv.Itoa(index))
				}
				return result
			})

			crawlThread(t, client)

			require.Len(t, client.posts, maxCrawlReplies+1, "the first post, and the replies that one crawl may load")
			require.LessOrEqual(t, client.requests, 2*(maxCrawlReplies+1), "each post, and its collection of replies")
		})
	}
}

// TestReplyCrawl_RepeatedReplies confirms that replies which name one another in a cycle, or the
// same reply over and over, end the crawl
func TestReplyCrawl_RepeatedReplies(t *testing.T) {

	const first = "https://remote.social/notes/1"
	const second = "https://remote.social/notes/2"

	client := newThreadClient(func(string) []string {
		return []string{first, first, second, threadRoot, second}
	})

	crawlThread(t, client)
	require.Equal(t, map[string]int{threadRoot: 1, first: 1, second: 1}, client.posts)
}

// TestReplyCrawl_OrdinaryThread confirms that a thread of several hundred replies is loaded whole,
// when one branch is much larger than the others and one is deeper than maxCrawlDepth
func TestReplyCrawl_OrdinaryThread(t *testing.T) {

	// The post has 300 replies.  The last has 150 of its own, and the last of those starts a chain of 100.
	thread := make(map[string][]string)

	// branch adds a number of replies to one post, and returns the last of them
	branch := func(parent string, count int) string {
		for index := range count {
			thread[parent] = append(thread[parent], parent+"-"+strconv.Itoa(index))
		}
		return thread[parent][count-1]
	}

	parent := branch(branch(threadRoot, 300), 150)

	for range 100 {
		parent = branch(parent, 1)
	}

	client := newThreadClient(func(url string) []string { return thread[url] })
	crawlThread(t, client)

	require.Len(t, client.posts, 551)

	for _, replies := range thread {
		for _, reply := range replies {
			require.Equal(t, 1, client.posts[reply], reply)
		}
	}
}

// TestReplyCrawl_Failures confirms which failed replies are tried again, and that one failure never
// stops the crawl from loading the rest of the thread
func TestReplyCrawl_Failures(t *testing.T) {

	const first = "https://remote.social/notes/1"
	const nested = "https://remote.social/notes/1/nested"
	const second = "https://remote.social/notes/2"

	serverError := derp.Internal("test", "Server error")
	rateLimit := derp.TooManyRequests("test", "Slow down", derp.WithRetryAfter(90*time.Second))
	longRateLimit := derp.TooManyRequests("test", "Slow down", derp.WithRetryAfter(48*time.Hour))

	// check crawls a thread whose first reply fails, and compares the waits and the posts it loaded
	check := func(name string, failingURL string, failures []error, expectedDelays []time.Duration, expectedPosts ...string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			client := newThreadClient(func(url string) []string {
				switch url {
				case threadRoot:
					return []string{first, second}
				case first:
					return []string{nested}
				}
				return nil
			})

			client.failures[failingURL] = failures
			delays := crawlThread(t, client)

			posts := make([]string, 0)
			for post := range client.posts {
				posts = append(posts, post)
			}

			require.Equal(t, expectedDelays, delays)
			require.ElementsMatch(t, append([]string{threadRoot}, expectedPosts...), posts)
		})
	}

	none := []time.Duration{}
	repeat := func(err error, count int) []error {
		result := make([]error, 0, count)
		for range count {
			result = append(result, err)
		}
		return result
	}

	check("a missing reply is skipped", first, repeat(derp.NotFound("test", "Gone"), 1), none, second)
	check("a server error is tried again later", first, repeat(serverError, 1), []time.Duration{crawlRetryDelay}, first, nested, second)
	check("a server error on the replies is tried again, though the post is cached", first+"/replies", repeat(serverError, 1), []time.Duration{crawlRetryDelay}, first, nested, second)
	check("a rate limit waits as long as the host asks", first, repeat(rateLimit, 1), []time.Duration{90 * time.Second}, first, nested, second)
	check("a rate limit on the replies waits, though the post is cached", first+"/replies", repeat(rateLimit, 1), []time.Duration{90 * time.Second}, first, nested, second)
	check("a rate limit that is too long skips the reply", first, repeat(longRateLimit, 1), none, second)

	// A failure without end stops after the limit
	check("an endless server error", first, repeat(serverError, 100),
		[]time.Duration{crawlRetryDelay, crawlRetryDelay, crawlRetryDelay, crawlRetryDelay}, second)
	check("an endless rate limit", first, repeat(rateLimit, 100),
		[]time.Duration{90 * time.Second, 90 * time.Second, 90 * time.Second, 90 * time.Second}, second)
}

// TestReplyCrawl_UnusableURLs confirms that a reply which cannot be loaded, or is too long to store, is not taken
func TestReplyCrawl_UnusableURLs(t *testing.T) {

	const usable = "https://remote.social/notes/1"

	client := newThreadClient(func(url string) []string {
		if url != threadRoot {
			return nil
		}
		return []string{"", "not a url", "javascript:alert(1)", "https://remote.social/" + strings.Repeat("a", maxCrawlURLLength), usable}
	})

	crawlThread(t, client)
	require.Equal(t, map[string]int{threadRoot: 1, usable: 1}, client.posts)
}

// TestOwnsReplyCrawl confirms which stored arguments start or carry a crawl
func TestOwnsReplyCrawl(t *testing.T) {

	require.False(t, ownsReplyCrawl(nil))
	require.False(t, ownsReplyCrawl(mapof.Any{"url": threadRoot, "depth": 1}), "one reply, stored by an older version")
	require.False(t, ownsReplyCrawl(mapof.Any{"url": threadRoot, "pending": []string{}}))
	require.True(t, ownsReplyCrawl(mapof.Any{"url": threadRoot, "force": true}))
	require.True(t, ownsReplyCrawl(mapof.Any{"url": threadRoot, "pending": []string{threadRoot}}))
}
