package mastodon

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// newActorClient returns a client serving the given documents and an actor whose featured address is set.
func newActorClient(featured any, documents map[string]map[string]any) *fakeClient {

	actor := map[string]any{"id": "https://a.example.com/users/ben", "type": "Person"}

	if featured != nil {
		actor["featured"] = featured
	}

	documents["https://a.example.com/users/ben"] = actor
	return &fakeClient{documents: documents}
}

// TestFeaturedPostURLs_ReadsEmbeddedPosts covers Mastodon's shape: a featured address whose collection holds the full posts.
func TestFeaturedPostURLs_ReadsEmbeddedPosts(t *testing.T) {

	client := newActorClient("https://a.example.com/users/ben/collections/featured", map[string]map[string]any{
		"https://a.example.com/users/ben/collections/featured": {
			"id": "https://a.example.com/users/ben/collections/featured", "type": "OrderedCollection", "totalItems": 2,
			"orderedItems": []any{
				map[string]any{"id": "https://a.example.com/users/ben/statuses/1", "type": "Note", "content": "pinned one"},
				map[string]any{"id": "https://a.example.com/users/ben/statuses/2", "type": "Note", "content": "pinned two"},
			},
		},
	})

	actor, err := client.Load("https://a.example.com/users/ben")
	require.NoError(t, err)

	require.Equal(t, []string{"https://a.example.com/users/ben/statuses/1", "https://a.example.com/users/ben/statuses/2"}, featuredPostURLs(client, actor, featuredMaxPosts))
}

// TestFeaturedPostURLs_ReadsAddressesAndPages covers a collection that lists plain addresses across two pages.
func TestFeaturedPostURLs_ReadsAddressesAndPages(t *testing.T) {

	client := newActorClient("https://a.example.com/featured", map[string]map[string]any{
		"https://a.example.com/featured": {
			"id": "https://a.example.com/featured", "type": "OrderedCollection",
			"first": "https://a.example.com/featured?page=1",
		},
		"https://a.example.com/featured?page=1": {
			"id": "https://a.example.com/featured?page=1", "type": "OrderedCollectionPage",
			"orderedItems": []any{"https://a.example.com/p/1", "https://a.example.com/p/2"}, "next": "https://a.example.com/featured?page=2",
		},
		"https://a.example.com/featured?page=2": {
			"id": "https://a.example.com/featured?page=2", "type": "OrderedCollectionPage",
			"orderedItems": []any{"https://a.example.com/p/3"},
		},
	})

	actor, err := client.Load("https://a.example.com/users/ben")
	require.NoError(t, err)

	require.Equal(t, []string{"https://a.example.com/p/1", "https://a.example.com/p/2", "https://a.example.com/p/3"}, featuredPostURLs(client, actor, featuredMaxPosts))
	require.Equal(t, []string{"https://a.example.com/p/1", "https://a.example.com/p/2"}, featuredPostURLs(client, actor, 2), "the limit is honoured")
}

// TestFeaturedPostURLs_YieldsNothingWhenThereIsNothingToRead covers no featured collection, an empty one, and one that cannot be loaded.
func TestFeaturedPostURLs_YieldsNothingWhenThereIsNothingToRead(t *testing.T) {

	none := newActorClient(nil, map[string]map[string]any{})
	actor, err := none.Load("https://a.example.com/users/ben")
	require.NoError(t, err)
	require.Empty(t, featuredPostURLs(none, actor, featuredMaxPosts))

	empty := newActorClient("https://a.example.com/featured", map[string]map[string]any{
		"https://a.example.com/featured": {"id": "https://a.example.com/featured", "type": "OrderedCollection", "totalItems": 0, "orderedItems": []any{}},
	})
	actor, err = empty.Load("https://a.example.com/users/ben")
	require.NoError(t, err)
	require.Empty(t, featuredPostURLs(empty, actor, featuredMaxPosts))

	broken := newActorClient("https://a.example.com/gone", map[string]map[string]any{})
	actor, err = broken.Load("https://a.example.com/users/ben")
	require.NoError(t, err)
	require.Empty(t, featuredPostURLs(broken, actor, featuredMaxPosts), "an unreadable collection is not an error")
}

// TestFeaturedPostURLs_SkipsItemsWithNoAddress confirms an embedded item needs an id to be listed
func TestFeaturedPostURLs_SkipsItemsWithNoAddress(t *testing.T) {

	client := newActorClient(map[string]any{
		"id": "https://a.example.com/featured", "type": "OrderedCollection",
		"orderedItems": []any{
			map[string]any{"type": "Note", "content": "no id"},
			"",
			"https://a.example.com/p/1",
		},
	}, map[string]map[string]any{})

	actor, err := client.Load("https://a.example.com/users/ben")
	require.NoError(t, err)

	require.Equal(t, []string{"https://a.example.com/p/1"}, featuredPostURLs(client, actor, featuredMaxPosts), "an embedded collection is read without a fetch")
	require.Equal(t, []string{}, featuredPostURLs(client, actor, 0), "a limit of zero lists nothing")
	require.Equal(t, []string{}, featuredPostURLs(client, streams.NilDocument(), featuredMaxPosts), "a nil actor has no pinned posts")
}

// TestRemoteFeatured_Live builds pinned posts from a remote profile on a real domain
func TestRemoteFeatured_Live(t *testing.T) {

	live := m2NewLocalLive(t)
	session := live.m2Session(t)
	auth := m2User()

	// A server that is not there: its port is closed, so a load fails at once and nothing is sent
	gone := httptest.NewServer(http.NotFoundHandler())
	goneURL := gone.URL
	gone.Close()

	actorURL := "https://pins.example/users/pat"
	knownURL := "https://pins.example/notes/known"
	plainURL := "https://pins.example/notes/plain"
	photoURL := "https://pins.example/notes/photo"
	emptyURL := "https://pins.example/notes/empty"

	live.m2CacheDocument(t, map[string]any{
		"id": actorURL, "type": "Person", "preferredUsername": "pat", "name": "Pat", "url": actorURL,
		"inbox":    "https://pins.example/users/pat/inbox",
		"featured": "https://pins.example/users/pat/featured",
	})
	live.m2CacheDocument(t, map[string]any{
		"id": "https://pins.example/users/pat/featured", "type": "OrderedCollection",
		"orderedItems": []any{knownURL, goneURL + "/notes/missing", emptyURL, plainURL, photoURL},
	})
	live.m2CacheDocument(t, map[string]any{"id": knownURL, "type": "Note", "content": "<p>in the feed</p>", "attributedTo": actorURL, "published": "2026-09-18T09:00:00Z"})
	live.m2CacheDocument(t, map[string]any{"id": plainURL, "type": "Note", "content": `<p>plain <a href="https://news.example/story">link</a></p>`, "attributedTo": actorURL, "published": "2026-09-17T09:00:00Z"})
	live.m2CacheDocument(t, map[string]any{"id": emptyURL, "type": "Note", "attributedTo": actorURL})
	live.m2CacheDocument(t, map[string]any{
		"id": photoURL, "type": "Note", "attributedTo": actorURL, "published": "2026-09-16T09:00:00Z",
		"attachment": []any{map[string]any{"type": "Document", "mediaType": "image/png", "url": "https://pins.example/media/1.png", "width": 640, "height": 480}},
	})

	// The first pinned post is already in the caller's news feed
	item := model.NewNewsItem()
	item.UserID = auth.UserID
	item.URL = knownURL
	item.Origin.URL = actorURL
	live.m2Save(t, "NewsFeed", &item)

	t.Run("pinned posts come back in the profile's order, without the unreadable and the empty ones", func(t *testing.T) {

		statuses, pageInfo, err := remoteFeaturedStatuses(live.factory, session, auth, actorURL)

		require.NoError(t, err)
		require.Equal(t, toot.PageInfo{}, pageInfo)
		require.Equal(t, []string{item.NewsItemID.Hex(), model.EncodeRemoteStatusID(plainURL), model.EncodeRemoteStatusID(photoURL)}, m2StatusIDs(statuses))

		for _, status := range statuses {
			require.True(t, status.Pinned)
			require.Equal(t, "pat", status.Account.Username)
		}

		require.Equal(t, "<p>in the feed</p>", statuses[0].Content)
		require.Equal(t, plainURL, statuses[1].URI)
		require.Len(t, statuses[2].MediaAttachments, 1, "a post with only a photo is kept")
	})

	t.Run("a caller without the post in their feed gets it by its encoded address", func(t *testing.T) {
		statuses, _, err := remoteFeaturedStatuses(live.factory, session, m2User(), actorURL)
		require.NoError(t, err)
		require.Equal(t, []string{model.EncodeRemoteStatusID(knownURL), model.EncodeRemoteStatusID(plainURL), model.EncodeRemoteStatusID(photoURL)}, m2StatusIDs(statuses))
	})

	t.Run("a profile that cannot be loaded has no pinned posts, and no error", func(t *testing.T) {
		statuses, pageInfo, err := remoteFeaturedStatuses(live.factory, session, auth, goneURL+"/users/nobody")
		require.NoError(t, err)
		require.Equal(t, []object.Status{}, statuses)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("a profile with no featured collection has no pinned posts", func(t *testing.T) {
		live.m2CacheDocument(t, map[string]any{"id": "https://pins.example/users/plain", "type": "Person", "preferredUsername": "plain", "inbox": "https://pins.example/users/plain/inbox"})
		statuses, _, err := remoteFeaturedStatuses(live.factory, session, auth, "https://pins.example/users/plain")
		require.NoError(t, err)
		require.Equal(t, []object.Status{}, statuses)
	})

	t.Run("one post is built from the feed when it is there, and from the document when it is not", func(t *testing.T) {

		client := live.factory.ActivityStream().UserClient(auth.UserID)
		account := object.Account{ID: "given", Username: "given"}

		known, err := client.Load(knownURL)
		require.NoError(t, err)
		fromFeed := remotePostStatus(client, live.factory, session, auth, newAccountMemo(), known, account)
		require.Equal(t, item.NewsItemID.Hex(), fromFeed.ID)
		require.Equal(t, "pat", fromFeed.Account.Username, "the feed post loads its own author")

		plain, err := client.Load(plainURL)
		require.NoError(t, err)
		fromDocument := remotePostStatus(client, live.factory, session, auth, newAccountMemo(), plain, account)
		require.Equal(t, model.EncodeRemoteStatusID(plainURL), fromDocument.ID)
		require.Equal(t, account, fromDocument.Account, "the document post takes the account it was given")
		require.Nil(t, fromDocument.Card, "its link is queued to be read, and shows no card yet")
		require.Empty(t, fromDocument.InReplyToID)
	})
}
