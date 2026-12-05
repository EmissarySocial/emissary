package service

import (
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// svcaBookmarkURLs returns the URL of each Bookmark, in the order given
func svcaBookmarkURLs(bookmarks []model.Bookmark) []string {

	result := make([]string, 0, len(bookmarks))

	for _, bookmark := range bookmarks {
		result = append(result, bookmark.URL)
	}

	return result
}

// TestBookmark_Lifecycle verifies that the lifecycle methods do nothing, and that the schema is the Bookmark schema
func TestBookmark_Lifecycle(t *testing.T) {

	service := NewBookmark()
	service.Refresh(nil)
	service.Close()

	require.Equal(t, Bookmark{}, service)

	bookmark := model.NewBookmark()
	bookmark.URL = "https://example.test/post/1"
	_, err := service.Schema().Validate(&bookmark)
	require.NoError(t, err)
}

// TestBookmark_SetAndUnset runs a User's bookmarks against a real MongoDB
func TestBookmark_SetAndUnset(t *testing.T) {

	session := svcaMongo(t)
	service := NewBookmark()

	alice := primitive.NewObjectID()
	bob := primitive.NewObjectID()

	const first = "https://example.test/post/1"
	const second = "https://example.test/post/2"

	// Set stores one Bookmark for each User and URL
	require.NoError(t, service.Set(session, alice, first))
	require.NoError(t, service.Set(session, alice, second))
	require.NoError(t, service.Set(session, bob, first))

	// Setting a Bookmark twice stores nothing new
	require.NoError(t, service.Set(session, alice, first))

	all, err := service.Query(session, exp.All())
	require.NoError(t, err)
	require.Len(t, all, 3)

	// LoadByUserAndURL finds the User's own Bookmark
	loaded := model.NewBookmark()
	require.NoError(t, service.LoadByUserAndURL(session, alice, first, &loaded))
	require.Equal(t, alice, loaded.UserID)
	require.Equal(t, first, loaded.URL)

	// QueryByUser returns only that User's Bookmarks, and honors extra criteria
	mine, err := service.QueryByUser(session, alice, exp.All())
	require.NoError(t, err)
	require.ElementsMatch(t, []string{first, second}, svcaBookmarkURLs(mine))

	filtered, err := service.QueryByUser(session, alice, exp.Equal("url", second), option.MaxRows(5))
	require.NoError(t, err)
	require.Equal(t, []string{second}, svcaBookmarkURLs(filtered))

	// FilterBookmarked reports only the URLs that the User bookmarked
	marked, err := service.FilterBookmarked(session, bob, []string{first, second, "https://example.test/none"})
	require.NoError(t, err)
	require.Equal(t, map[string]bool{first: true}, marked)

	// No URLs means no query, and an empty map
	empty, err := service.FilterBookmarked(session.fail("Bookmark.Query"), bob, nil)
	session.heal()
	require.NoError(t, err)
	require.Empty(t, empty)
	require.NotNil(t, empty)

	// Unset removes only the named Bookmark
	require.NoError(t, service.Unset(session, alice, first))
	err = service.LoadByUserAndURL(session, alice, first, &loaded)
	require.True(t, derp.IsNotFound(err))
	require.NoError(t, service.LoadByUserAndURL(session, bob, first, &loaded))

	// Unsetting a missing Bookmark is not an error
	require.NoError(t, service.Unset(session, alice, first))

	// The delete is physical, so no tombstone remains
	count, err := session.Collection("Bookmark").Count(exp.Equal("userId", alice))
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
}

// TestBookmark_Save_Validation verifies that Save refuses a Bookmark its schema refuses
func TestBookmark_Save_Validation(t *testing.T) {

	session := svcaMemory(t)
	service := NewBookmark()

	// check defines one URL that Save refuses
	check := func(name string, url string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			bookmark := model.NewBookmark()
			bookmark.UserID = primitive.NewObjectID()
			bookmark.URL = url
			err := service.Save(session, &bookmark, "test")
			require.Error(t, err)
			require.Equal(t, "service.Bookmark.Save", derp.Location(err))
		})
	}

	check("an empty URL is refused", "")
	check("a URL over 2048 characters is refused", "https://example.test/"+strings.Repeat("a", 2048))

	// Set reports the same refusal
	err := service.Set(session, primitive.NewObjectID(), "")
	require.Error(t, err)
	require.Equal(t, "service.Bookmark.Set", derp.Location(err))
}

// TestBookmark_DatabaseErrors verifies that each database failure is wrapped and returned
func TestBookmark_DatabaseErrors(t *testing.T) {

	service := NewBookmark()
	userID := primitive.NewObjectID()
	const url = "https://example.test/post/1"

	t.Run("Load wraps a failed load", func(t *testing.T) {
		session := svcaMemory(t).fail("Bookmark.Load")
		bookmark := model.NewBookmark()
		err := service.Load(session, exp.All(), &bookmark)
		svcaRequireFault(t, err)
		require.Equal(t, "service.Bookmark.Load", derp.Location(err))
	})

	t.Run("Set reports a failed lookup", func(t *testing.T) {
		session := svcaMemory(t).fail("Bookmark.Load")
		err := service.Set(session, userID, url)
		svcaRequireFault(t, err)
		require.Equal(t, "service.Bookmark.Set", derp.Location(err))
	})

	t.Run("Set reports a failed save", func(t *testing.T) {
		session := svcaMemory(t).fail("Bookmark.Save")
		err := service.Set(session, userID, url)
		svcaRequireFault(t, err)
		require.Equal(t, "service.Bookmark.Set", derp.Location(err))
	})

	t.Run("Unset reports a failed lookup", func(t *testing.T) {
		session := svcaMemory(t).fail("Bookmark.Load")
		err := service.Unset(session, userID, url)
		svcaRequireFault(t, err)
		require.Equal(t, "service.Bookmark.Unset", derp.Location(err))
	})

	t.Run("Unset reports a failed delete", func(t *testing.T) {
		session := svcaMongo(t)
		require.NoError(t, service.Set(session, userID, url))
		err := service.Unset(session.fail("Bookmark.HardDelete"), userID, url)
		svcaRequireFault(t, err)
		require.Equal(t, "service.Bookmark.Delete", derp.Location(err))
	})

	t.Run("FilterBookmarked reports a failed query", func(t *testing.T) {
		session := svcaMemory(t).fail("Bookmark.Query")
		result, err := service.FilterBookmarked(session, userID, []string{url})
		svcaRequireFault(t, err)
		require.Nil(t, result)
	})

	t.Run("QueryByUser returns a failed query with an empty slice", func(t *testing.T) {
		session := svcaMemory(t).fail("Bookmark.Query")
		result, err := service.QueryByUser(session, userID, exp.All())
		svcaRequireFault(t, err)
		require.Empty(t, result)
	})
}
