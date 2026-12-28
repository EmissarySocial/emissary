package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestDeletedBookmarkURL finds the address of a deleted post that the User bookmarked, and never of
// one they did not
func TestDeletedBookmarkURL(t *testing.T) {

	// Step 1: A domain, and a User
	factory, session, auth := newSearchTestFactory(t)

	// Step 2: Delete a post on this server, and a feed item, after saving them
	deletedStream := func(address string) string {
		stream := model.NewStream()
		stream.URL = address
		require.NoError(t, session.Collection("Stream").Save(&stream, "Fixture"))
		require.NoError(t, session.Collection("Stream").Delete(&stream, "Fixture"))
		return stream.StreamID.Hex()
	}

	deletedNewsItem := func(address string) string {
		newsItem := model.NewNewsItem()
		newsItem.UserID = auth.UserID
		newsItem.URL = address
		require.NoError(t, session.Collection("NewsFeed").Save(&newsItem, "Fixture"))
		require.NoError(t, session.Collection("NewsFeed").Delete(&newsItem, "Fixture"))
		return newsItem.NewsItemID.Hex()
	}

	bookmarkedPost := deletedStream("http://localhost/@bob/posts/1")
	otherPost := deletedStream("http://localhost/@bob/posts/2")
	feedItem := deletedNewsItem("https://remote.example/posts/3")

	require.NoError(t, factory.Bookmark().Set(session, auth.UserID, "http://localhost/@bob/posts/1"))
	require.NoError(t, factory.Bookmark().Set(session, auth.UserID, "https://remote.example/posts/3"))

	// Step 3: A bookmarked post that was deleted is still found, so its bookmark can be removed
	address, ok := deletedBookmarkURL(factory, session, auth, bookmarkedPost)
	require.True(t, ok)
	require.Equal(t, "http://localhost/@bob/posts/1", address)

	address, ok = deletedBookmarkURL(factory, session, auth, feedItem)
	require.True(t, ok, "a deleted feed item is found too")
	require.Equal(t, "https://remote.example/posts/3", address)

	address, ok = deletedBookmarkURL(factory, session, auth, boostWrapperID(feedItem))
	require.True(t, ok, "and by its boost ID")
	require.Equal(t, "https://remote.example/posts/3", address)

	// Step 4: RULE: A deleted post that the User never bookmarked reveals nothing
	_, ok = deletedBookmarkURL(factory, session, auth, otherPost)
	require.False(t, ok)

	// Step 5: Removing the bookmark by that address works
	require.NoError(t, factory.Bookmark().Unset(session, auth.UserID, address))
	_, ok = deletedBookmarkURL(factory, session, auth, feedItem)
	require.False(t, ok, "the bookmark is gone")

	// Gone, and forgotten
}
