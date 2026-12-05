package mastodon

import (
	"strconv"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// m1HiddenArticle saves an unpublished article by a User, which only its author may view
func m1HiddenArticle(t *testing.T, site *m1Site, author model.User) model.Stream {

	t.Helper()

	stream := model.NewStream()
	stream.TemplateID = "article-markdown"
	stream.StateID.Set("default")
	stream.ParentID = author.UserID
	stream.AttributedTo = author.PersonLink()
	stream.Token.Set(stream.StreamID.Hex())
	stream.URL = site.factory.Host() + "/" + stream.StreamID.Hex()
	stream.Label = "Hidden Draft"

	m1Save(t, site.session(t), "Stream", &stream)
	return stream
}

// TestBookmarks covers bookmarking, unbookmarking and listing against a real database
func TestBookmarks(t *testing.T) {

	site := m1NewSite(t)
	remote := m1NewRemote(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	localStatus, local := site.post(t, alice, "A local post", "")
	hidden := m1HiddenArticle(t, site, alice)

	actorURL := remote.actor("carol")
	remoteURL := remote.note("/notes/1", actorURL, "<p>remote post</p>", nil)
	feedURL := remote.note("/notes/2", actorURL, "<p>post in the feed</p>", nil)
	newsItem := site.newsItem(t, bob, feedURL, actorURL, 500)

	bookmark := PostStatus_Bookmark(site.server)
	unbookmark := PostStatus_Unbookmark(site.server)

	// stored reports whether a User has a bookmark on an address
	stored := func(user model.User, address string) bool {
		return isBookmarked(site.factory, session, user.UserID, address)
	}

	t.Run("a local post is bookmarked by its Stream ID", func(t *testing.T) {
		status, err := bookmark(m1Auth(bob), txn.PostStatus_Bookmark{Host: site.host, ID: localStatus.ID})
		require.NoError(t, err)
		require.Equal(t, localStatus.ID, status.ID)
		require.True(t, status.Bookmarked)
		require.True(t, stored(bob, local.URL))
		require.False(t, stored(alice, local.URL), "the bookmark belongs to the caller alone")
	})

	t.Run("bookmarking twice keeps one bookmark", func(t *testing.T) {
		status, err := bookmark(m1Auth(bob), txn.PostStatus_Bookmark{Host: site.host, ID: localStatus.ID})
		require.NoError(t, err)
		require.True(t, status.Bookmarked)

		bookmarks, err := site.factory.Bookmark().QueryByUser(session, bob.UserID, queryExpression(txn.GetBookmarks{}))
		require.NoError(t, err)
		require.Len(t, bookmarks, 1)
	})

	t.Run("a post on another server is bookmarked by its encoded address", func(t *testing.T) {
		status, err := bookmark(m1Auth(bob), txn.PostStatus_Bookmark{Host: site.host, ID: model.EncodeRemoteStatusID(remoteURL)})
		require.NoError(t, err)
		require.Equal(t, remoteURL, status.URI)
		require.Equal(t, "<p>remote post</p>", status.Content)
		require.Equal(t, "carol", status.Account.Username)
		require.True(t, status.Bookmarked)
		require.True(t, stored(bob, remoteURL))
	})

	t.Run("a post in the feed is bookmarked by its NewsItem ID, and keeps that ID", func(t *testing.T) {
		status, err := bookmark(m1Auth(bob), txn.PostStatus_Bookmark{Host: site.host, ID: newsItem.NewsItemID.Hex()})
		require.NoError(t, err)
		require.Equal(t, newsItem.NewsItemID.Hex(), status.ID)
		require.True(t, status.Bookmarked)
		require.True(t, stored(bob, feedURL))
	})

	t.Run("a bare web address is accepted as a status ID", func(t *testing.T) {
		status, err := bookmark(m1Auth(alice), txn.PostStatus_Bookmark{Host: site.host, ID: remoteURL})
		require.NoError(t, err)
		require.Equal(t, remoteURL, status.URI)
		require.True(t, stored(alice, remoteURL))
	})

	t.Run("an ID that names no web address is a 404, and nothing is saved", func(t *testing.T) {
		for _, id := range []string{"", "not-an-id", primitive.NewObjectID().Hex(), "p_", "p_!!!", "/relative/path", "mailto:a@example.com", "http://[::1", "\xff"} {
			status, err := bookmark(m1Auth(alice), txn.PostStatus_Bookmark{Host: site.host, ID: id})
			require.True(t, derp.IsNotFound(err), "%q", id)
			require.Equal(t, "handler.mastodon.PostStatus_Bookmark", derp.Location(err))
			require.Equal(t, object.Status{}, status)
		}
	})

	t.Run("a post the caller may not view cannot be bookmarked", func(t *testing.T) {
		status, err := bookmark(m1Auth(bob), txn.PostStatus_Bookmark{Host: site.host, ID: hidden.StreamID.Hex()})
		m1RequireFailure(t, err, "Viewing stream")
		require.True(t, derp.IsForbidden(err))
		require.Equal(t, object.Status{}, status)
		require.False(t, stored(bob, hidden.URL))
	})

	t.Run("a post that cannot be fetched cannot be bookmarked", func(t *testing.T) {
		_, err := bookmark(m1Auth(bob), txn.PostStatus_Bookmark{Host: site.host, ID: model.EncodeRemoteStatusID(m1DeadURL)})
		m1RequireFailure(t, err, "Loading status")
		require.False(t, stored(bob, m1DeadURL))
	})

	t.Run("the list is newest first, skips what cannot be loaded, and still pages by every bookmark", func(t *testing.T) {

		// A bookmark whose post has since gone away
		require.NoError(t, site.factory.Bookmark().Set(session, bob.UserID, m1DeadURL))

		statuses, pageInfo, err := GetBookmarks(site.server)(m1Auth(bob), txn.GetBookmarks{Host: site.host})
		require.NoError(t, err)
		require.Len(t, statuses, 3, "the unreachable post is left out")
		require.Equal(t, newsItem.NewsItemID.Hex(), statuses[0].ID)
		require.Equal(t, remoteURL, statuses[1].URI)
		require.Equal(t, localStatus.ID, statuses[2].ID)

		for _, status := range statuses {
			require.True(t, status.Bookmarked)
		}

		require.NotEmpty(t, pageInfo.MinID)
		require.Empty(t, pageInfo.MaxID, "four bookmarks do not fill a page of twenty")
	})

	t.Run("a full page offers the next one, and the cursors page by date", func(t *testing.T) {

		statuses, first, err := GetBookmarks(site.server)(m1Auth(bob), txn.GetBookmarks{Host: site.host, Limit: 2})
		require.NoError(t, err)
		require.Len(t, statuses, 1, "the page holds the unreachable post and the feed post")
		require.NotEmpty(t, first.MaxID)

		statuses, second, err := GetBookmarks(site.server)(m1Auth(bob), txn.GetBookmarks{Host: site.host, Limit: 2, MaxID: first.MaxID})
		require.NoError(t, err)
		require.Len(t, statuses, 2)
		require.Equal(t, remoteURL, statuses[0].URI)
		require.Equal(t, localStatus.ID, statuses[1].ID)

		older, err := strconv.ParseInt(second.MinID, 10, 64)
		require.NoError(t, err)
		newer, err := strconv.ParseInt(first.MaxID, 10, 64)
		require.NoError(t, err)
		require.Less(t, older, newer)

		statuses, last, err := GetBookmarks(site.server)(m1Auth(bob), txn.GetBookmarks{Host: site.host, Limit: 2, MaxID: second.MaxID})
		require.NoError(t, err)
		require.Empty(t, statuses)
		require.Equal(t, toot.PageInfo{}, last)

		statuses, _, err = GetBookmarks(site.server)(m1Auth(bob), txn.GetBookmarks{Host: site.host, MinID: first.MinID})
		require.NoError(t, err)
		require.Empty(t, statuses, "nothing is newer than the newest")
	})

	t.Run("an oversized or negative limit is clamped", func(t *testing.T) {
		for _, limit := range []int64{-1, 0, 41, 1 << 40} {
			statuses, _, err := GetBookmarks(site.server)(m1Auth(bob), txn.GetBookmarks{Host: site.host, Limit: limit})
			require.NoError(t, err)
			require.Len(t, statuses, 3)
		}
	})

	t.Run("a User with no bookmarks, or no account, gets an empty list", func(t *testing.T) {
		for _, auth := range []model.Authorization{{}, {UserID: primitive.NewObjectID()}} {
			statuses, pageInfo, err := GetBookmarks(site.server)(auth, txn.GetBookmarks{Host: site.host})
			require.NoError(t, err)
			require.Equal(t, []object.Status{}, statuses)
			require.Equal(t, toot.PageInfo{}, pageInfo)
		}
	})

	t.Run("markBookmarked flags only the caller's bookmarks, and survives a failed lookup", func(t *testing.T) {
		statuses := []object.Status{{URI: local.URL}, {URI: "https://remote.example/never"}, {URI: "", Bookmarked: true}}
		markBookmarked(site.factory, session, bob.UserID, statuses)
		require.True(t, statuses[0].Bookmarked)
		require.False(t, statuses[1].Bookmarked)
		require.False(t, statuses[2].Bookmarked, "a status with no address is never bookmarked")

		kept := []object.Status{{URI: local.URL, Bookmarked: true}}
		markBookmarked(site.factory, site.deadSession(t), alice.UserID, kept)
		require.True(t, kept[0].Bookmarked, "a failed lookup changes nothing")

		markBookmarked(site.factory, session, bob.UserID, nil)
	})

	t.Run("bookmarksToStatuses accepts an empty list", func(t *testing.T) {
		require.Equal(t, []object.Status{}, bookmarksToStatuses(site.factory, session, m1Auth(bob), nil))
	})

	t.Run("unbookmarking removes the bookmark, and doing it again is harmless", func(t *testing.T) {
		for range 2 {
			status, err := unbookmark(m1Auth(bob), txn.PostStatus_Unbookmark{Host: site.host, ID: localStatus.ID})
			require.NoError(t, err)
			require.Equal(t, localStatus.ID, status.ID)
			require.False(t, status.Bookmarked)
			require.False(t, stored(bob, local.URL))
		}

		require.True(t, stored(bob, remoteURL), "other bookmarks are untouched")
	})

	t.Run("unbookmarking a post that cannot be loaded fails, and leaves the bookmark", func(t *testing.T) {
		_, err := unbookmark(m1Auth(bob), txn.PostStatus_Unbookmark{Host: site.host, ID: model.EncodeRemoteStatusID(m1DeadURL)})
		m1RequireFailure(t, err, "Loading status")
		require.Equal(t, "handler.mastodon.PostStatus_Unbookmark", derp.Location(err))

		// This looks wrong: a bookmark on a post that has gone away can never be removed
		require.True(t, stored(bob, m1DeadURL))
	})

	t.Run("an unknown host is refused", func(t *testing.T) {
		_, _, err := GetBookmarks(site.server)(m1Auth(bob), txn.GetBookmarks{Host: "unknown.example"})
		m1RequireFailure(t, err, "Unrecognized Domain")

		_, err = bookmark(m1Auth(bob), txn.PostStatus_Bookmark{Host: "unknown.example", ID: localStatus.ID})
		m1RequireFailure(t, err, "Unrecognized Domain")

		_, err = unbookmark(m1Auth(bob), txn.PostStatus_Unbookmark{Host: "", ID: localStatus.ID})
		m1RequireFailure(t, err, "Unrecognized Domain")
	})

	t.Run("a closed database fails the list", func(t *testing.T) {
		closed := m1ClosedSite(t)
		statuses, _, err := GetBookmarks(closed.server)(m1Auth(bob), txn.GetBookmarks{Host: closed.host})
		m1RequireFailure(t, err, "Querying bookmarks")
		require.Nil(t, statuses)
	})

	// setStatusBookmarked's "Saving bookmark" branch needs the database to fail after the post has
	// loaded through the same session, which no test can arrange without a seam on the Bookmark service
	t.Run("a remote post still loads while the database is failing", func(t *testing.T) {
		status, err := statusForBookmarkURL(site.factory, site.deadSession(t), m1Auth(alice), remoteURL)
		require.NoError(t, err, "the post itself needs no database")
		require.Equal(t, remoteURL, status.URI)
	})
}
