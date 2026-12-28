package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/asattribution"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/emissary/tools/ascacherules"
	"github.com/EmissarySocial/emissary/tools/ashash"
	"github.com/EmissarySocial/emissary/tools/asnormalizer"
	"github.com/EmissarySocial/emissary/tools/asrules"
	"github.com/EmissarySocial/emissary/tools/assanitizer"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/EmissarySocial/sherlock/activitypub"
	"github.com/EmissarySocial/sherlock/feed"
	"github.com/EmissarySocial/sherlock/tombstone"
	"github.com/EmissarySocial/sherlock/webpage"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// These tests read a feed through the production layers that matter to it, with ascache over a
// real replica set, because a stored item is found only by what the cache wrote.  They skip when
// no database is reachable.

// TestFeedReader_FullStack_FeedLoadsAsAnActor confirms that a feed's address answers as an actor
// through the whole stack, with no option that asks for one.
func TestFeedReader_FullStack_FeedLoadsAsAnActor(t *testing.T) {

	database := newCycleTestDatabase(t)
	server := newFeedTestServer(t, feedTestRSS)
	cache := newFeedTestStack(database)

	actor := loadWithin(t, cache.AppClient(), server.URL)

	require.Equal(t, server.URL, actor.ID())
	require.Equal(t, vocab.ActorTypeService, actor.Type())
	require.Equal(t, "Test Feed", actor.Name())
	require.True(t, isFeedActor(actor))

	// The second load is the cached actor, and is still a feed once BSON has decoded it
	again := loadWithin(t, cache.AppClient(), server.URL)
	require.True(t, ascache.FromCache(again))
	require.True(t, isFeedActor(again))
	require.Equal(t, int32(1), server.requests.Load())
}

// TestFeedReader_FullStack_PageLoadsAsItsFeed confirms that a web page loads as the actor of the
// feed it links, when that feed names the page as its home, and that an article does not.
func TestFeedReader_FullStack_PageLoadsAsItsFeed(t *testing.T) {

	database := newCycleTestDatabase(t)

	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	page := `<html><head><link rel="alternate" type="application/rss+xml" href="/feed.xml"></head><body>Hello</body></html>`

	mux.HandleFunc("/feed.xml", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/rss+xml")
		_, _ = writer.Write([]byte(strings.Replace(feedTestRSS, "<link>https://example.com/</link>", "<link>"+server.URL+"/channel</link>", 1)))
	})

	mux.HandleFunc("/channel", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/html")
		_, _ = writer.Write([]byte(page))
	})

	mux.HandleFunc("/channel/article", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/html")
		_, _ = writer.Write([]byte(page))
	})

	cache := newFeedTestStack(database)

	// The channel's page is the feed's home, so it answers as the feed's actor, under the feed's id
	actor := loadWithin(t, cache.AppClient(), server.URL+"/channel")
	require.Equal(t, server.URL+"/feed.xml", actor.ID())
	require.Equal(t, "Test Feed", actor.Name())
	require.True(t, isFeedActor(actor))

	// An article links the same feed, and is not the channel
	_, err := cache.AppClient().Load(server.URL + "/channel/article")
	require.Error(t, err)
}

// TestFeedReader_FullStack_PollStoresItemsThatLoadByID confirms that each item a poll stores is
// then read by its own id, from the cache alone, by every later poll and page view.
func TestFeedReader_FullStack_PollStoresItemsThatLoadByID(t *testing.T) {

	database := newCycleTestDatabase(t)
	server := newFeedTestServer(t, feedTestRSS)
	cache := newFeedTestStack(database)
	newsFeed := &fakeNewsFeed{}
	reader := FeedReader{cache: cache, newsFeed: newsFeed}

	first := feedTestFollowing(server.URL)
	_, isFeed, err := reader.Poll(nil, &first)

	require.NoError(t, err)
	require.True(t, isFeed)
	require.Len(t, newsFeed.documents, 2)

	// Every filed item loads by its id, and no request is made for it
	requests := server.requests.Load()

	for _, document := range newsFeed.documents {
		stored := loadWithin(t, cache.AppClient(), document.ID())
		require.Equal(t, document.ID(), stored.ID())
		require.Equal(t, document.Name(), stored.Name())
		require.Equal(t, server.URL, stored.AttributedTo().ID())
	}

	require.Equal(t, requests, server.requests.Load())

	// Each item is stored to outlive the purge, which deletes by this date alone
	count, err := database.Collection("Document").CountDocuments(context.Background(), bson.M{
		"object.emissary:feed": server.URL,
		"expires":              bson.M{"$gt": time.Now().Add(feedItemLifetime - time.Hour).Unix()},
	})

	require.NoError(t, err)
	require.Equal(t, int64(2), count)

	// A second follower's poll reads the same feed with no request, and files the same items
	second := feedTestFollowing(server.URL)
	_, isFeed, err = reader.Poll(nil, &second)

	require.NoError(t, err)
	require.True(t, isFeed)
	require.Len(t, newsFeed.documents, 4)
	require.Equal(t, requests, server.requests.Load())
}

// TestFeedReader_FullStack_UnmarkedFragmentIsNotServed confirms that a document saved under a
// fragment of another document's id, without the feed marker, is never read back by that id.
func TestFeedReader_FullStack_UnmarkedFragmentIsNotServed(t *testing.T) {

	// Key planting: an inbox handler saves what a remote actor sent, under an id of the sender's choosing
	database := newCycleTestDatabase(t)
	server := newFeedTestServer(t, feedTestRSS)
	cache := newFeedTestStack(database)

	planted := server.URL + "#main-key"

	require.NoError(t, cache.Save(streams.NewDocument(map[string]any{
		vocab.PropertyID:           planted,
		vocab.PropertyType:         "Key",
		vocab.PropertyPublicKeyPEM: "PEM-ATTACKER",
	})))

	// The lookup falls back to the document at the base address, which defines no such key
	document, err := cache.AppClient().Load(planted)

	if err == nil {
		require.NotEqual(t, "PEM-ATTACKER", document.PublicKeyPEM())
		return
	}

	require.True(t, derp.IsNotFound(err), err)
}

/******************************************
 * Helpers
 ******************************************/

// feedTestStack is a client stack over a real cache, which satisfies feedCache
type feedTestStack struct {
	client streams.Client
}

// newFeedTestStack builds the layers of service.ActivityStream.Client that a feed passes through,
// in the same order, with ascache over the given database
func newFeedTestStack(database *mongo.Database) feedTestStack {

	var cacheDatabase data.Server = mongodb.NewServer(database)

	// httptest serves from 127.0.0.1, which the transport's SSRF guard refuses by default
	var client streams.Client = activitypub.New(
		activitypub.WithUserAgent("emissary-test"),
		activitypub.WithAllowPrivateIPs(true),
		activitypub.WithFallback(feed.Fallback),
	)

	client = webpage.New(client, webpage.WithAllowPrivateIPs(true))
	client = tombstone.New(client)
	client = assanitizer.New(client, model.NamespaceEmissary)
	client = asattribution.New(client)
	client = ascacherules.New(client)
	client = ascache.New(client, nil, cacheDatabase, model.ActorTypeApplication, primitive.NilObjectID, "feed.test", ascache.WithIgnoreHeaders())
	client = clients.NewCarpool().Client(client, cycleSigner)
	client = asrules.New(client, cycleRuleChecker)

	return feedTestStack{
		client: ashash.New(client, ashash.WithStoredFragments(IsFeedItem, ascache.WithCacheOnly())),
	}
}

// AppClient returns the whole stack
func (stack feedTestStack) AppClient() streams.Client {
	return stack.client
}

// Save stamps and stores a document, as service.ActivityStream.Save does
func (stack feedTestStack) Save(document streams.Document) error {
	asnormalizer.Stamp(&document)
	return stack.client.Save(document)
}

// UserAgent names the test in each request
func (stack feedTestStack) UserAgent() string {
	return "emissary-test"
}

// AllowPrivateIPs lets the reader reach httptest, which serves from 127.0.0.1
func (stack feedTestStack) AllowPrivateIPs() bool {
	return true
}
