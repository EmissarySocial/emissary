package mastodon

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestMarkHomeRead_IgnoresNonNewsItemIDs confirms a marker that names no NewsItem marks nothing and never fails.
// The nil service proves no lookup is attempted: reaching it would panic.
func TestMarkHomeRead_IgnoresNonNewsItemIDs(t *testing.T) {

	userID := primitive.NewObjectID()

	for _, lastReadID := range []string{"12345", "p_aHR0cHM6Ly9leGFtcGxlLmNvbS8x", "not-an-id"} {
		require.NoError(t, markHomeRead(nil, nil, userID, lastReadID), lastReadID)
	}
}

// TestMarkers covers GetMarkers, PostMarker and markHomeRead against a real news feed
func TestMarkers(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	// reload returns the stored copy of a NewsItem
	reload := func(t *testing.T, newsItem model.NewsItem) model.NewsItem {
		t.Helper()
		result := model.NewNewsItem()
		require.NoError(t, site.factory.NewsFeed().LoadByID(session, newsItem.UserID, newsItem.NewsItemID, &result))
		return result
	}

	blank := map[string]object.Marker{"home": {}, "notifications": {}}

	t.Run("GetMarkers is blank for a User whose feed is empty", func(t *testing.T) {
		markers, err := GetMarkers(site.server)(m1Auth(alice), txn.GetMarkers{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, blank, markers)
	})

	oldest := site.newsItem(t, alice, "https://remote.example/notes/1", "https://remote.example/users/x", 100)
	middle := site.newsItem(t, alice, "https://remote.example/notes/2", "https://remote.example/users/x", 200)
	newest := site.newsItem(t, alice, "https://remote.example/notes/3", "https://remote.example/users/x", 300)
	other := site.newsItem(t, bob, "https://remote.example/notes/4", "https://remote.example/users/x", 50)

	t.Run("GetMarkers is blank until something has been read", func(t *testing.T) {
		markers, err := GetMarkers(site.server)(m1Auth(alice), txn.GetMarkers{Host: site.host, Timeline: []string{"home"}})
		require.NoError(t, err)
		require.Equal(t, blank, markers)
	})

	t.Run("PostMarker with nothing to mark answers with no markers", func(t *testing.T) {
		markers, err := PostMarker(site.server)(m1Auth(alice), txn.PostMarker{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, map[string]object.Marker{}, markers)
	})

	t.Run("PostMarker echoes a notifications marker without storing anything", func(t *testing.T) {
		transaction := txn.PostMarker{Host: site.host}
		transaction.Notifications.LastReadID = "anything at all"

		markers, err := PostMarker(site.server)(m1Auth(alice), transaction)
		require.NoError(t, err)
		require.Len(t, markers, 1)
		require.Equal(t, "anything at all", markers["notifications"].LastReadID)
		require.NotEmpty(t, markers["notifications"].UpdatedAt)
	})

	t.Run("PostMarker ignores a home marker that names no NewsItem, and still echoes it", func(t *testing.T) {
		for _, lastReadID := range []string{"12345", "not-an-id", primitive.NewObjectID().Hex(), other.NewsItemID.Hex()} {
			transaction := txn.PostMarker{Host: site.host}
			transaction.Home.LastReadID = lastReadID

			markers, err := PostMarker(site.server)(m1Auth(alice), transaction)
			require.NoError(t, err, lastReadID)
			require.Equal(t, lastReadID, markers["home"].LastReadID)
		}

		require.True(t, reload(t, oldest).NotRead())
		require.True(t, reload(t, other).NotRead(), "another User's NewsItem is never marked")
	})

	t.Run("PostMarker marks the named NewsItem and everything ranked before it", func(t *testing.T) {
		transaction := txn.PostMarker{Host: site.host}
		transaction.Home.LastReadID = middle.NewsItemID.Hex()
		transaction.Notifications.LastReadID = "77"

		markers, err := PostMarker(site.server)(m1Auth(alice), transaction)
		require.NoError(t, err)
		require.Len(t, markers, 2)
		require.Equal(t, middle.NewsItemID.Hex(), markers["home"].LastReadID)
		require.Equal(t, markers["home"].UpdatedAt, markers["notifications"].UpdatedAt)

		require.True(t, reload(t, oldest).IsRead())
		require.True(t, reload(t, middle).IsRead())
		require.True(t, reload(t, newest).NotRead(), "a newer NewsItem stays unread")
		require.True(t, reload(t, other).NotRead())
	})

	t.Run("GetMarkers points the home timeline at the newest NewsItem read", func(t *testing.T) {
		markers, err := GetMarkers(site.server)(m1Auth(alice), txn.GetMarkers{Host: site.host, Timeline: []string{"home"}})
		require.NoError(t, err)
		require.Len(t, markers, 2)
		require.Equal(t, object.Marker{}, markers["notifications"], "the notifications marker is always blank")
		require.Equal(t, middle.NewsItemID.Hex(), markers["home"].LastReadID)
		require.Equal(t, model.MastodonDate(time.UnixMilli(reload(t, middle).UpdateDate)), markers["home"].UpdatedAt)
	})

	t.Run("markHomeRead is harmless on a NewsItem that is already read", func(t *testing.T) {
		require.NoError(t, markHomeRead(session, site.factory.NewsFeed(), alice.UserID, middle.NewsItemID.Hex()))
		require.True(t, reload(t, newest).NotRead())
	})

	t.Run("markHomeRead reports a database failure", func(t *testing.T) {
		err := markHomeRead(site.deadSession(t), site.factory.NewsFeed(), alice.UserID, newest.NewsItemID.Hex())
		m1RequireFailure(t, err, "Loading NewsItem")
		require.False(t, derp.IsNotFound(err))
	})

	t.Run("an unknown host is refused", func(t *testing.T) {
		_, err := GetMarkers(site.server)(m1Auth(alice), txn.GetMarkers{Host: "unknown.example"})
		m1RequireFailure(t, err, "Invalid Domain")

		_, err = PostMarker(site.server)(m1Auth(alice), txn.PostMarker{Host: ""})
		m1RequireFailure(t, err, "Invalid Domain")
	})

	t.Run("a closed database fails both endpoints", func(t *testing.T) {
		closed := m1ClosedSite(t)

		_, err := GetMarkers(closed.server)(m1Auth(alice), txn.GetMarkers{Host: closed.host})
		m1RequireFailure(t, err, "Loading read position")
		require.False(t, derp.IsNotFound(err))

		transaction := txn.PostMarker{Host: closed.host}
		transaction.Home.LastReadID = newest.NewsItemID.Hex()
		markers, err := PostMarker(closed.server)(m1Auth(alice), transaction)
		m1RequireFailure(t, err, "Marking home timeline read")
		require.Nil(t, markers)
	})
}

// FuzzMarkHomeRead confirms a marker that is not an ObjectID is ignored before any lookup
func FuzzMarkHomeRead(f *testing.F) {

	for _, seed := range []string{"", "12345", "not-an-id", "p_aHR0cHM6Ly9leGFtcGxlLmNvbS8x", "6a00000000000000000000zz", "\xff\xfe", " 6a0000000000000000000001"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, lastReadID string) {

		// A real ObjectID would reach the nil service, which only the database tests may do
		if _, err := primitive.ObjectIDFromHex(lastReadID); err == nil {
			t.Skip()
		}

		require.NoError(t, markHomeRead(nil, nil, primitive.NewObjectID(), lastReadID))
	})
}
