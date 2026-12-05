package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestNewBookmark confirms the constructor mints a unique ID and leaves every other field empty.
func TestNewBookmark(t *testing.T) {

	first := NewBookmark()
	second := NewBookmark()

	require.False(t, first.BookmarkID.IsZero())
	require.NotEqual(t, first.BookmarkID, second.BookmarkID)
	require.True(t, first.UserID.IsZero())
	require.Empty(t, first.URL)
	require.True(t, first.IsNew())
}

// TestBookmark_ID confirms ID returns the hex form of the BookmarkID, zero value included.
func TestBookmark_ID(t *testing.T) {

	bookmark := Bookmark{BookmarkID: objectID("5e5e5e5e5e5e5e5e5e5e5e5e")}
	require.Equal(t, "5e5e5e5e5e5e5e5e5e5e5e5e", bookmark.ID())

	require.Equal(t, primitive.NilObjectID.Hex(), Bookmark{}.ID())
}
