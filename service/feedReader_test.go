package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/EmissarySocial/sherlock/feed"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// feedTestFirstPublished is the date of feedTestRSS's first item, recent enough to be filed
var feedTestFirstPublished = time.Now().UTC().Truncate(time.Hour).Add(-48 * time.Hour)

// feedTestRSS is a feed of two dated items a day apart, newest first, which names no interval of its own
var feedTestRSS = `<?xml version="1.0"?>
<rss version="2.0"><channel>
<title>Test Feed</title><link>https://example.com/</link><description>Words</description>
<item><guid>two</guid><title>Second</title><link>https://example.com/2</link><pubDate>` + feedTestFirstPublished.Add(24*time.Hour).Format(http.TimeFormat) + `</pubDate></item>
<item><guid>one</guid><title>First</title><link>https://example.com/1</link><pubDate>` + feedTestFirstPublished.Format(http.TimeFormat) + `</pubDate></item>
</channel></rss>`

// TestFeedReader_Poll_FirstPollFetchesAndFilesEveryItem pins the whole first poll of a feed
func TestFeedReader_Poll_FirstPollFetchesAndFilesEveryItem(t *testing.T) {

	server := newFeedTestServer(t, feedTestRSS)
	reader, cache, newsFeed := newTestFeedReader()
	following := feedTestFollowing(server.URL)

	wait, isFeed, err := reader.Poll(nil, &following)

	require.NoError(t, err)
	require.True(t, isFeed)
	require.Equal(t, int32(1), server.requests.Load())

	// The feed names no interval and has two dated items, so it waits the maximum
	require.InDelta(t, feedMaximumInterval.Seconds(), wait.Seconds(), 5)

	// The actor is cached under the feed's address, with its validators
	actor, exists := cache.documents[server.URL]
	require.True(t, exists)
	require.Equal(t, "Test Feed", actor.Name())
	require.Equal(t, `"v1"`, actor.HTTPHeader().Get(headerETag))
	require.False(t, feedIsDue(actor))

	// Both items are filed oldest first, each stored as a marked document of its own
	require.Len(t, newsFeed.documents, 2)
	require.Equal(t, "First", newsFeed.documents[0].Name())
	require.Equal(t, "Second", newsFeed.documents[1].Name())

	for _, document := range newsFeed.documents {
		stored, exists := cache.documents[document.ID()]
		require.True(t, exists)
		require.True(t, IsFeedItem(stored))
		require.Equal(t, server.URL, stored.Get(model.PropertyEmissaryFeed).String())
	}
}

// TestFeedReader_Poll_SecondFollowerMakesNoRequest pins that one fetch serves every follower
func TestFeedReader_Poll_SecondFollowerMakesNoRequest(t *testing.T) {

	server := newFeedTestServer(t, feedTestRSS)
	reader, cache, newsFeed := newTestFeedReader()

	first := feedTestFollowing(server.URL)
	second := feedTestFollowing(server.URL)

	_, _, err := reader.Poll(nil, &first)
	require.NoError(t, err)

	saves := cache.saves

	_, isFeed, err := reader.Poll(nil, &second)
	require.NoError(t, err)
	require.True(t, isFeed)

	// The second follower reads the cached feed: no request, no cache write, and both items filed
	require.Equal(t, int32(1), server.requests.Load())
	require.Equal(t, saves, cache.saves)
	require.Len(t, newsFeed.documents, 4)
}

// TestFeedReader_Poll_DueFeedSendsItsValidators pins the conditional request and the 304 path
func TestFeedReader_Poll_DueFeedSendsItsValidators(t *testing.T) {

	server := newFeedTestServer(t, feedTestRSS)
	reader, cache, newsFeed := newTestFeedReader()
	following := feedTestFollowing(server.URL)

	_, _, err := reader.Poll(nil, &following)
	require.NoError(t, err)

	// Make the cached feed due
	cache.documents[server.URL].HTTPHeader().Set(headerFeedDue, "1")

	_, isFeed, err := reader.Poll(nil, &following)
	require.NoError(t, err)
	require.True(t, isFeed)

	// The server saw the validator and answered 304; the feed is scheduled again with the same interval
	require.Equal(t, int32(2), server.requests.Load())
	require.Equal(t, `"v1"`, server.lastIfNoneMatch.Load())

	actor := cache.documents[server.URL]
	require.False(t, feedIsDue(actor))
	require.Equal(t, `"v1"`, actor.HTTPHeader().Get(headerETag))
	require.Equal(t, feedMaximumInterval, feedHeaderInterval(actor.HTTPHeader()))
	require.Len(t, newsFeed.documents, 4)
}

// TestFeedReader_Poll_KeepsTheFirstPublishedDate pins that a feed cannot move an item it already sent
func TestFeedReader_Poll_KeepsTheFirstPublishedDate(t *testing.T) {

	server := newFeedTestServer(t, feedTestRSS)
	reader, cache, _ := newTestFeedReader()
	following := feedTestFollowing(server.URL)

	_, _, err := reader.Poll(nil, &following)
	require.NoError(t, err)

	// The feed changes, and gives its first item a new date
	server.setBody(`<?xml version="1.0"?><rss version="2.0"><channel><title>Test Feed</title>
<item><guid>one</guid><title>First, edited</title><pubDate>Fri, 04 Dec 2026 10:00:00 GMT</pubDate></item>
</channel></rss>`, `"v2"`)
	cache.documents[server.URL].HTTPHeader().Set(headerFeedDue, "1")

	_, _, err = reader.Poll(nil, &following)
	require.NoError(t, err)

	itemID := feedTestItemID(t, cache, server.URL, "First, edited")
	stored := cache.documents[itemID]

	require.Equal(t, "First, edited", stored.Name())
	require.Equal(t, feedTestFirstPublished, stored.Published().UTC())
}

// TestFeedReader_Poll_LeavesOldItemsOutOfTheNewsfeed pins that an item past the poll horizon is
// stored but not filed, so a row the daily purge removed does not come back
func TestFeedReader_Poll_LeavesOldItemsOutOfTheNewsfeed(t *testing.T) {

	old := time.Now().UTC().Add(-NewsItemPollHorizon).Add(-time.Hour).Format(http.TimeFormat)
	recent := time.Now().UTC().Add(-NewsItemPollHorizon).Add(time.Hour).Format(http.TimeFormat)

	server := newFeedTestServer(t, `<?xml version="1.0"?><rss version="2.0"><channel><title>Test Feed</title>
<item><guid>old</guid><title>Old</title><pubDate>`+old+`</pubDate></item>
<item><guid>recent</guid><title>Recent</title><pubDate>`+recent+`</pubDate></item>
<item><guid>undated</guid><title>Undated</title></item>
</channel></rss>`)

	reader, cache, newsFeed := newTestFeedReader()
	following := feedTestFollowing(server.URL)

	_, isFeed, err := reader.Poll(nil, &following)
	require.NoError(t, err)
	require.True(t, isFeed)

	// The old item is filed nowhere; the recent and undated items are filed
	filed := []string{}
	for _, document := range newsFeed.documents {
		filed = append(filed, document.Name())
	}

	require.ElementsMatch(t, []string{"Recent", "Undated"}, filed)

	// Every item is still stored, so the feed's copy stays whole
	require.NotEmpty(t, feedTestItemID(t, cache, server.URL, "Old"))
	require.NotEmpty(t, feedTestItemID(t, cache, server.URL, "Recent"))
	require.NotEmpty(t, feedTestItemID(t, cache, server.URL, "Undated"))
}

// TestFeedReader_Poll_DatesAnUndatedItemByItsFirstCaching pins that an undated item keeps the date
// it was first stored with, so it leaves the newsfeed once that date is past the poll horizon
func TestFeedReader_Poll_DatesAnUndatedItemByItsFirstCaching(t *testing.T) {

	server := newFeedTestServer(t, `<?xml version="1.0"?><rss version="2.0"><channel><title>Test Feed</title>
<item><guid>undated</guid><title>Undated</title></item>
</channel></rss>`)

	reader, cache, newsFeed := newTestFeedReader()
	following := feedTestFollowing(server.URL)

	// The first poll dates the item by the time it was stored, and files it
	before := time.Now().Add(-time.Second)
	_, _, err := reader.Poll(nil, &following)
	require.NoError(t, err)
	require.Len(t, newsFeed.documents, 1)

	itemID := feedTestItemID(t, cache, server.URL, "Undated")
	require.False(t, cache.documents[itemID].Published().Before(before), "dated by its first caching")

	// The stored date ages past the horizon, as it would over 90 days of polls
	aged := cache.documents[itemID].Map()
	aged[vocab.PropertyPublished] = time.Now().Add(-NewsItemPollHorizon).Add(-time.Hour).UTC().Format(time.RFC3339)
	cache.documents[itemID] = streams.NewDocument(aged)

	// The next fetch keeps the stored date, and does not file the item again
	newsFeed.documents = nil
	cache.documents[server.URL].HTTPHeader().Set(headerFeedDue, "1")

	_, _, err = reader.Poll(nil, &following)
	require.NoError(t, err)
	require.Empty(t, newsFeed.documents)
	require.True(t, IsPastPollHorizon(cache.documents[itemID], time.Now()), "the stored date is kept")
}

// TestFeedReader_Poll_NotAFeed pins what is handed back to the ActivityPub poll
func TestFeedReader_Poll_NotAFeed(t *testing.T) {

	t.Run("an address that answers a web page", func(t *testing.T) {
		server := newFeedTestServer(t, `<html><body>Hello</body></html>`)
		reader, cache, newsFeed := newTestFeedReader()
		following := feedTestFollowing(server.URL)

		_, isFeed, err := reader.Poll(nil, &following)

		require.NoError(t, err)
		require.False(t, isFeed)
		require.Empty(t, cache.documents)
		require.Empty(t, newsFeed.documents)
	})

	t.Run("a cached actor with an inbox", func(t *testing.T) {
		server := newFeedTestServer(t, feedTestRSS)
		reader, cache, _ := newTestFeedReader()
		following := feedTestFollowing(server.URL)

		cache.documents[server.URL] = streams.NewDocument(map[string]any{
			vocab.PropertyID:     server.URL,
			vocab.PropertyType:   vocab.ActorTypePerson,
			vocab.PropertyInbox:  server.URL + "/inbox",
			vocab.PropertyOutbox: server.URL + "/outbox",
		})

		_, isFeed, err := reader.Poll(nil, &following)

		require.NoError(t, err)
		require.False(t, isFeed)
		require.Zero(t, server.requests.Load())
	})
}

// TestFeedReader_Poll_Failures pins the errors that the poll consumer classifies
func TestFeedReader_Poll_Failures(t *testing.T) {

	// check defines one failing status, and the code the caller must see
	check := func(name string, status int, want int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			server := newFeedTestServer(t, feedTestRSS)
			server.status.Store(int32(status))
			reader, _, newsFeed := newTestFeedReader()
			following := feedTestFollowing(server.URL)

			_, isFeed, err := reader.Poll(nil, &following)

			require.Error(t, err)
			require.True(t, isFeed)
			require.Equal(t, want, derp.ErrorCode(err))
			require.Empty(t, newsFeed.documents)
		})
	}

	check("410 ends the Following", http.StatusGone, http.StatusGone)
	check("404 is a failure", http.StatusNotFound, http.StatusNotFound)
	check("429 is rescheduled", http.StatusTooManyRequests, http.StatusTooManyRequests)
}

// TestFeedReader_Poll_SkipsItemsItDidNotMake pins that only fragments of the feed's own id are filed
func TestFeedReader_Poll_SkipsItemsItDidNotMake(t *testing.T) {

	reader, cache, newsFeed := newTestFeedReader()
	actorID := "https://feed.example/rss"
	following := feedTestFollowing(actorID)

	// A cached feed that is not due, whose outbox names a document on another host and a bare URL
	header := http.Header{}
	header.Set(headerFeedDue, strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))

	cache.documents[actorID] = streams.NewDocument(map[string]any{
		vocab.PropertyID:   actorID,
		vocab.PropertyType: vocab.ActorTypeService,
		vocab.PropertyOutbox: map[string]any{
			vocab.PropertyType: vocab.CoreTypeOrderedCollection,
			vocab.PropertyOrderedItems: []any{
				map[string]any{vocab.PropertyID: "https://victim.example/actor#main-key", vocab.PropertyType: "Article"},
				"https://victim.example/post",
				map[string]any{vocab.PropertyID: actorID + "#abc", vocab.PropertyType: "Article", vocab.PropertyName: "Mine"},
			},
		},
	}, streams.WithHTTPHeader(header))

	_, isFeed, err := reader.Poll(nil, &following)

	require.NoError(t, err)
	require.True(t, isFeed)
	require.Len(t, newsFeed.documents, 1)
	require.Equal(t, actorID+"#abc", newsFeed.documents[0].ID())
	require.NotContains(t, cache.documents, "https://victim.example/actor#main-key")
}

// TestFeedReader_Refresh_ServesEveryFollowerWithOneRequest pins the feed task: one fetch stores the
// feed and its items, and each follower's poll after it files the items with no request
func TestFeedReader_Refresh_ServesEveryFollowerWithOneRequest(t *testing.T) {

	server := newFeedTestServer(t, feedTestRSS)
	reader, cache, newsFeed := newTestFeedReader()

	isFeed, err := reader.Refresh(server.URL)
	require.NoError(t, err)
	require.True(t, isFeed)
	require.Equal(t, int32(1), server.requests.Load())

	// The items are stored, and filed in no newsfeed
	require.Len(t, cache.documents, 3)
	require.Empty(t, newsFeed.documents)

	// A second refresh before the feed is due makes no request
	isFeed, err = reader.Refresh(server.URL)
	require.NoError(t, err)
	require.True(t, isFeed)
	require.Equal(t, int32(1), server.requests.Load())

	// Each follower's poll reads what the refresh stored
	saves := cache.saves

	for range 3 {
		following := feedTestFollowing(server.URL)
		_, isFeed, err := reader.Poll(nil, &following)
		require.NoError(t, err)
		require.True(t, isFeed)
	}

	require.Equal(t, int32(1), server.requests.Load())
	require.Equal(t, saves, cache.saves)
	require.Len(t, newsFeed.documents, 6)
}

// TestFeedReader_Refresh_UpdatesStoredItems pins that a refresh writes an edited item again
func TestFeedReader_Refresh_UpdatesStoredItems(t *testing.T) {

	server := newFeedTestServer(t, feedTestRSS)
	reader, cache, _ := newTestFeedReader()

	_, err := reader.Refresh(server.URL)
	require.NoError(t, err)

	server.setBody(`<?xml version="1.0"?><rss version="2.0"><channel><title>Test Feed</title>
<item><guid>one</guid><title>First, edited</title><pubDate>Mon, 02 Nov 2026 10:00:00 GMT</pubDate></item>
</channel></rss>`, `"v2"`)
	cache.documents[server.URL].HTTPHeader().Set(headerFeedDue, "1")

	_, err = reader.Refresh(server.URL)
	require.NoError(t, err)

	itemID := feedTestItemID(t, cache, server.URL, "First, edited")
	require.Equal(t, "First, edited", cache.documents[itemID].Name())
}

// TestFeedReader_Refresh_NotAFeed pins that an address that is not a feed is left to each follower's poll
func TestFeedReader_Refresh_NotAFeed(t *testing.T) {

	server := newFeedTestServer(t, `<html><body>Hello</body></html>`)
	reader, cache, _ := newTestFeedReader()

	isFeed, err := reader.Refresh(server.URL)

	require.NoError(t, err)
	require.False(t, isFeed)
	require.Empty(t, cache.documents)
}

// TestFeedReader_Refresh_Failures pins the errors that the feed task records on every follower
func TestFeedReader_Refresh_Failures(t *testing.T) {

	for _, status := range []int{http.StatusGone, http.StatusNotFound, http.StatusTooManyRequests} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			server := newFeedTestServer(t, feedTestRSS)
			server.status.Store(int32(status))
			reader, cache, _ := newTestFeedReader()

			isFeed, err := reader.Refresh(server.URL)

			require.Error(t, err)
			require.True(t, isFeed)
			require.Equal(t, status, derp.ErrorCode(err))
			require.Empty(t, cache.documents)
		})
	}
}

// TestIsFeedItem pins the marker that separates a stored feed item from every other cached document
func TestIsFeedItem(t *testing.T) {

	// check defines one document, and whether it counts as a feed item
	check := func(name string, value any, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, IsFeedItem(streams.NewDocument(value)))
		})
	}

	check("a marked fragment of its feed", map[string]any{"id": "https://a.example/rss#1", model.PropertyEmissaryFeed: "https://a.example/rss"}, true)
	check("a fragment with no marker", map[string]any{"id": "https://a.example/actor#main-key"}, false)
	check("a marker that names another feed", map[string]any{"id": "https://a.example/actor#main-key", model.PropertyEmissaryFeed: "https://a.example/rss"}, false)
	check("a marker that is not a string", map[string]any{"id": "https://a.example/rss#1", model.PropertyEmissaryFeed: true}, false)
	check("a marked document with no fragment", map[string]any{"id": "https://a.example/rss", model.PropertyEmissaryFeed: "https://a.example/rss"}, false)
	check("an id that is only a fragment", map[string]any{"id": "#1", model.PropertyEmissaryFeed: ""}, false)
	check("a bare URL", "https://a.example/rss#1", false)
	check("nothing", nil, false)
}

// TestIsFeedActor pins the shape that separates a feed from an account
func TestIsFeedActor(t *testing.T) {

	embedded := map[string]any{"type": "OrderedCollection", "orderedItems": []any{}}

	// check defines one actor, and whether it counts as a feed
	check := func(name string, value any, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, isFeedActor(streams.NewDocument(value)))
		})
	}

	check("an embedded outbox and no inbox", map[string]any{"id": "https://a.example/rss", "outbox": embedded}, true)
	check("an inbox", map[string]any{"id": "https://a.example/u", "inbox": "https://a.example/u/inbox", "outbox": embedded}, false)
	check("an outbox by URL", map[string]any{"id": "https://a.example/u", "outbox": "https://a.example/u/outbox"}, false)
	check("no outbox", map[string]any{"id": "https://a.example/u"}, false)
	check("a bare URL", "https://a.example/u", false)
	check("nothing", nil, false)
}

// TestFeedInterval pins how long a feed waits between fetches
func TestFeedInterval(t *testing.T) {

	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

	// every returns items published one gap apart
	every := func(count int, gap time.Duration) []feed.Item {
		result := make([]feed.Item, count)
		for index := range result {
			result[index].Published = start.Add(-time.Duration(index) * gap)
		}
		return result
	}

	require.Equal(t, 2*time.Hour, feedInterval(feed.Feed{TTL: 2 * time.Hour}, time.Hour))
	require.Equal(t, 3*time.Hour, feedInterval(feed.Feed{TTL: 2 * time.Hour}, 3*time.Hour))
	require.Equal(t, time.Hour, feedInterval(feed.Feed{Items: every(10, 6*time.Hour)}, time.Hour))
	require.Equal(t, 6*time.Hour, feedInterval(feed.Feed{Items: every(10, 6*time.Hour)}, 0))
	require.Equal(t, feedMaximumInterval, feedInterval(feed.Feed{Items: every(2, time.Minute)}, 0))
	require.Equal(t, feedMaximumInterval, feedInterval(feed.Feed{Items: make([]feed.Item, 10)}, 0))
	require.Equal(t, feedMaximumInterval, feedInterval(feed.Feed{}, 0))

	// One long silence does not hide a feed that is usually busy
	busy := append(every(9, time.Hour), feed.Item{Published: start.Add(-1000 * time.Hour)})
	require.Equal(t, time.Hour, feedInterval(feed.Feed{Items: busy}, 0))
}

// TestFeedHeader pins the clamp, the stored interval, and which validators are kept
func TestFeedHeader(t *testing.T) {

	previous := http.Header{}
	previous.Set(headerETag, `"old"`)
	previous.Set(headerLastModified, "Mon, 02 Nov 2026 10:00:00 GMT")

	// A response with no validators keeps the ones the request was made with
	header := feedHeader(previous, feed.Response{Header: http.Header{}}, time.Second)
	require.Equal(t, `"old"`, header.Get(headerETag))
	require.Equal(t, "Mon, 02 Nov 2026 10:00:00 GMT", header.Get(headerLastModified))
	require.Equal(t, feedMinimumInterval, feedHeaderInterval(header))

	// A new validator replaces the old one, and an interval that is too long is shortened
	response := feed.Response{Header: http.Header{}}
	response.Header.Set(headerETag, `"new"`)

	header = feedHeader(previous, response, 1000*time.Hour)
	require.Equal(t, `"new"`, header.Get(headerETag))
	require.Equal(t, feedMaximumInterval, feedHeaderInterval(header))

	due, err := strconv.ParseInt(header.Get(headerFeedDue), 10, 64)
	require.NoError(t, err)
	require.InDelta(t, time.Now().Add(feedMaximumInterval).Unix(), due, 5)

	// A header that this service did not write has no interval, and is due
	require.Zero(t, feedHeaderInterval(http.Header{}))
	require.Zero(t, feedHeaderInterval(http.Header{headerCacheControl: []string{"max-age=soon"}}))
	require.True(t, feedIsDue(streams.NewDocument(map[string]any{"id": "https://a.example/rss"})))
}

/******************************************
 * Helpers
 ******************************************/

// feedTestServer serves one feed, counts its requests, and answers 304 to a matching validator
type feedTestServer struct {
	URL             string
	requests        atomic.Int32
	status          atomic.Int32
	lastIfNoneMatch atomic.Value
	body            atomic.Value
	etag            atomic.Value
}

// newFeedTestServer starts a server for the given feed, which stops when the test ends
func newFeedTestServer(t *testing.T, body string) *feedTestServer {

	t.Helper()

	result := &feedTestServer{}
	result.setBody(body, `"v1"`)
	result.lastIfNoneMatch.Store("")

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {

		result.requests.Add(1)
		result.lastIfNoneMatch.Store(request.Header.Get("If-None-Match"))

		if status := int(result.status.Load()); status != 0 {
			writer.WriteHeader(status)
			return
		}

		etag, _ := result.etag.Load().(string)
		writer.Header().Set("ETag", etag)

		if request.Header.Get("If-None-Match") == etag {
			writer.WriteHeader(http.StatusNotModified)
			return
		}

		body, _ := result.body.Load().(string)
		writer.Header().Set("Content-Type", "application/rss+xml")
		_, _ = writer.Write([]byte(body))
	}))

	t.Cleanup(server.Close)
	result.URL = server.URL + "/feed"

	return result
}

// setBody replaces the feed that the server answers with, and its validator
func (server *feedTestServer) setBody(body string, etag string) {
	server.body.Store(body)
	server.etag.Store(etag)
}

// fakeFeedCache is an in-memory cache that satisfies both feedCache and streams.Client
type fakeFeedCache struct {
	documents map[string]streams.Document
	saves     int
}

// AppClient returns the cache itself, which answers only what it has stored
func (cache *fakeFeedCache) AppClient() streams.Client {
	return cache
}

// UserAgent names the test in each request
func (cache *fakeFeedCache) UserAgent() string {
	return "emissary-test"
}

// AllowPrivateIPs lets the reader reach httptest, which serves from 127.0.0.1
func (cache *fakeFeedCache) AllowPrivateIPs() bool {
	return true
}

// SetRootClient does nothing, because this client has no layers
func (cache *fakeFeedCache) SetRootClient(streams.Client) {}

// Load returns a stored document, or NotFound.  It makes no request, as a cache-only load does.
func (cache *fakeFeedCache) Load(url string, _ ...any) (streams.Document, error) {

	document, exists := cache.documents[url]

	if !exists {
		return streams.NilDocument(), derp.NotFound("fakeFeedCache.Load", "Document is not cached", url)
	}

	return document, nil
}

// Save stores a copy of a document as JSON would, so that nothing is shared with the caller
func (cache *fakeFeedCache) Save(document streams.Document) error {

	encoded, err := json.Marshal(document.Value())

	if err != nil {
		return err
	}

	value := map[string]any{}

	if err := json.Unmarshal(encoded, &value); err != nil {
		return err
	}

	cache.saves++
	cache.documents[document.ID()] = streams.NewDocument(value, streams.WithClient(cache), streams.WithHTTPHeader(document.HTTPHeader().Clone()))

	return nil
}

// Delete removes a stored document
func (cache *fakeFeedCache) Delete(url string) error {
	delete(cache.documents, url)
	return nil
}

// fakeNewsFeed records every document that the reader files
type fakeNewsFeed struct {
	documents []streams.Document
}

// SaveNewsItem records the document, in the order it arrived
func (newsFeed *fakeNewsFeed) SaveNewsItem(_ data.Session, _ *model.Following, document streams.Document, _ string) error {
	newsFeed.documents = append(newsFeed.documents, document)
	return nil
}

// newTestFeedReader returns a FeedReader over an empty in-memory cache and newsfeed
func newTestFeedReader() (FeedReader, *fakeFeedCache, *fakeNewsFeed) {

	cache := &fakeFeedCache{documents: make(map[string]streams.Document)}
	newsFeed := &fakeNewsFeed{}

	return FeedReader{cache: cache, newsFeed: newsFeed}, cache, newsFeed
}

// feedTestFollowing returns a polled Following of the given feed
func feedTestFollowing(feedURL string) model.Following {

	result := model.NewFollowing()
	result.Method = model.FollowingMethodPoll
	result.URL = feedURL
	result.ProfileURL = feedURL

	return result
}

// feedTestItemID returns the id of the stored item with the given name
func feedTestItemID(t *testing.T, cache *fakeFeedCache, actorID string, name string) string {

	t.Helper()

	for id, document := range cache.documents {
		if (id != actorID) && (document.Name() == name) {
			return id
		}
	}

	require.Fail(t, "No stored item is named "+name)
	return ""
}
