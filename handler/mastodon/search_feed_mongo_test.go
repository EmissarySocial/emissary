package mastodon

import (
	"context"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// saveFeedItem adds a post to a User's feed
func saveFeedItem(t *testing.T, session data.Session, userID primitive.ObjectID, url string, publishDate int64) {

	t.Helper()

	newsItem := model.NewNewsItem()
	newsItem.UserID = userID
	newsItem.URL = url
	newsItem.PublishDate = publishDate
	require.NoError(t, session.Collection("NewsFeed").Save(&newsItem, "test"))
}

// TestSearchFeed confirms that a User finds posts in their own feed, and nothing else
func TestSearchFeed(t *testing.T) {

	const public = "https://remote.example/notes/public"
	const mine = "https://remote.example/notes/mine"
	const private = "https://remote.example/notes/private"
	const other = "https://remote.example/notes/other"
	const blocked = "https://remote.example/notes/blocked"
	const expired = "https://remote.example/notes/expired"
	const mallory = "https://evil.example/mallory"

	factory, session, authorization := newSearchTestFactory(t)
	bob := primitive.NewObjectID()

	post := func(url string, author string, to string) streams.Document {
		return streams.NewDocument(map[string]any{
			vocab.PropertyID:           url,
			vocab.PropertyType:         vocab.ObjectTypeNote,
			vocab.PropertyAttributedTo: author,
			vocab.PropertyTo:           to,
			vocab.PropertyContent:      "<p>A photo of a lake</p>",
			"sensitive":                true,
		})
	}

	const ann = "https://remote.example/ann"
	cache := factory.ActivityStream()

	// Posts saved for everyone
	for _, url := range []string{public, other} {
		require.NoError(t, cache.Save(post(url, ann, vocab.NamespaceActivityStreamsPublic)))
	}

	require.NoError(t, cache.Save(post(blocked, mallory, vocab.NamespaceActivityStreamsPublic)))

	// Posts that only one User may read
	require.NoError(t, cache.SaveForUser(authorization.UserID, post(mine, ann, ann+"/followers")))
	require.NoError(t, cache.SaveForUser(bob, post(private, ann, ann+"/followers")))

	// Everything but "other" is in this User's feed, and "expired" is no longer in the cache
	for _, url := range []string{public, mine, private, blocked, expired} {
		saveFeedItem(t, session, authorization.UserID, url, 1)
	}

	saveFeedItem(t, session, bob, other, 1)
	saveSearchBlock(t, session, authorization.UserID, mallory)

	search := func(authorization model.Authorization, query string) []string {
		parsed := model.ParseTextQuery(query)
		factory.User().ResolveAuthors(session, authorization.UserID, &parsed)
		newsItems, err := factory.NewsFeed().Search(t.Context(), session, authorization.UserID, parsed)
		require.NoError(t, err)

		urls := make([]string, 0)
		for _, newsItem := range newsItems {
			urls = append(urls, newsItem.URL)
		}
		return urls
	}

	require.ElementsMatch(t, []string{public, mine}, search(authorization, "photo"))
	require.ElementsMatch(t, []string{public, mine}, search(authorization, `"photo of a lake"`))
	require.Empty(t, search(authorization, `"lake photo"`))
	require.Empty(t, search(authorization, "photo -lake"))
	require.Empty(t, search(authorization, "zebra"))

	// Filters are checked against each post in the feed
	require.ElementsMatch(t, []string{public, mine}, search(authorization, "is:sensitive -has:media"))
	require.Empty(t, search(authorization, "photo has:poll"))
	require.Empty(t, search(authorization, "photo before:1970-01-01"))
	require.ElementsMatch(t, []string{public, mine}, search(authorization, "photo during:1970-01-01"))
	require.Empty(t, search(authorization, public), "a link is not searched for as words")
	require.Empty(t, search(model.NewAuthorization(), "photo"), "signed out")
}

// TestSearchStatuses_Feed confirms that a post in the feed comes back complete, and that a slow server
// leaves out its own post and no other
func TestSearchStatuses_Feed(t *testing.T) {

	factory, session, authorization := newSearchTestFactory(t)

	// One server answers at once, and the other waits
	release := make(chan struct{})
	_, quick := newSearchRemote(t, func() {})
	slowAuthor, slow := newSearchRemote(t, func() { <-release })
	defer close(release)

	_, err := factory.ActivityStream().UserClient(authorization.UserID).Load(quick)
	require.NoError(t, err)

	require.NoError(t, factory.ActivityStream().Save(streams.NewDocument(map[string]any{
		vocab.PropertyID:           slow,
		vocab.PropertyType:         vocab.ObjectTypeNote,
		vocab.PropertyAttributedTo: slowAuthor,
		vocab.PropertyTo:           vocab.NamespaceActivityStreamsPublic,
		vocab.PropertyContent:      "Hello slowly",
	})))

	for url, author := range map[string]string{quick: "", slow: slowAuthor} {
		newsItem := model.NewNewsItem()
		newsItem.UserID = authorization.UserID
		newsItem.URL = url
		newsItem.Origin.URL = author
		newsItem.PublishDate = 1
		require.NoError(t, session.Collection("NewsFeed").Save(&newsItem, "test"))
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	statuses, err := searchStatuses(ctx, factory, session, authorization, "hello", 20, 0)
	require.NoError(t, err)
	require.Len(t, statuses, 1)
	require.Equal(t, quick, statuses[0].URI)
	require.Contains(t, statuses[0].Content, "Hello from afar")
	require.NotEmpty(t, statuses[0].ID)
}
