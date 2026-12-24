package mastodon

import (
	"testing"

	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// TestApplyBookmark removes a bookmark whose post is gone, but bookmarks only a post that loads
func TestApplyBookmark(t *testing.T) {

	const statusID = "p_example"
	const postURL = "https://remote.example/posts/1"

	gone := func() (object.Status, error) { return object.Status{}, derp.NotFound("test", "post is gone") }
	found := func() (object.Status, error) { return object.Status{ID: statusID, Content: "Hello"}, nil }

	// saver records whether the bookmark was saved
	saver := func(saved *bool) func() error {
		return func() error { *saved = true; return nil }
	}

	t.Run("UnbookmarkAGonePost", func(t *testing.T) {
		saved := false
		status, err := applyBookmark(statusID, postURL, false, gone, saver(&saved), "test")
		require.NoError(t, err)
		require.True(t, saved, "the bookmark is removed")
		require.Equal(t, statusID, status.ID)
		require.Equal(t, postURL, status.URL)
		require.False(t, status.Bookmarked)
	})

	t.Run("BookmarkAGonePost", func(t *testing.T) {
		saved := false
		_, err := applyBookmark(statusID, postURL, true, gone, saver(&saved), "test")
		require.True(t, derp.IsNotFound(err))
		require.False(t, saved, "nothing is bookmarked")
	})

	t.Run("BookmarkAPostThatLoads", func(t *testing.T) {
		saved := false
		status, err := applyBookmark(statusID, postURL, true, found, saver(&saved), "test")
		require.NoError(t, err)
		require.True(t, saved)
		require.True(t, status.Bookmarked)
		require.Equal(t, "Hello", status.Content)
	})

	t.Run("SaveFails", func(t *testing.T) {
		_, err := applyBookmark(statusID, postURL, false, found, func() error { return derp.Internal("test", "database down") }, "test")
		require.Error(t, err)
	})
}
