package model

import (
	"strings"
	"testing"

	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
)

// TestBookmarkSchema confirms every Bookmark property round-trips through the schema.
func TestBookmarkSchema(t *testing.T) {

	bookmark := NewBookmark()
	s := schema.New(BookmarkSchema())

	table := []tableTestItem{
		{"bookmarkId", "123412341234123412341234", nil},
		{"userId", "123456781234567812345678", nil},
		{"url", "https://example.com/notes/1", nil},
	}

	tableTest_Schema(t, &s, &bookmark, table)
}

// TestBookmarkSchema_Validate confirms the schema accepts a complete Bookmark and rejects bad values.
func TestBookmarkSchema_Validate(t *testing.T) {

	s := schema.New(BookmarkSchema())

	// checkValid defines one Bookmark that passes validation
	checkValid := func(name string, url string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			bookmark := NewBookmark()
			bookmark.URL = url
			_, err := s.Validate(&bookmark)
			require.NoError(t, err)
		})
	}

	// checkInvalid defines one Bookmark that fails validation
	checkInvalid := func(name string, url string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			bookmark := NewBookmark()
			bookmark.URL = url
			_, err := s.Validate(&bookmark)
			require.Error(t, err)
		})
	}

	checkValid("an https URL is accepted", "https://example.com/notes/1")
	checkValid("a URL of exactly 2048 bytes is accepted", "https://example.com/"+strings.Repeat("a", 2028))

	checkInvalid("an empty URL is refused because it is required", "")
	checkInvalid("a URL of 2049 bytes is refused", "https://example.com/"+strings.Repeat("a", 2029))
}

// TestBookmark_GetPointer confirms only "url" is exposed as a pointer.
func TestBookmark_GetPointer(t *testing.T) {

	bookmark := NewBookmark()
	bookmark.URL = "https://example.com/original"

	pointer, ok := bookmark.GetPointer("url")
	require.True(t, ok)

	// Writing through the pointer changes the Bookmark
	urlPointer, isString := pointer.(*string)
	require.True(t, isString)
	*urlPointer = "https://example.com/changed"
	require.Equal(t, "https://example.com/changed", bookmark.URL)

	for _, name := range []string{"", "URL", "bookmarkId", "userId", "unknown", " url"} {
		pointer, ok := bookmark.GetPointer(name)
		require.False(t, ok, "name %q", name)
		require.Nil(t, pointer, "name %q", name)
	}
}

// TestBookmark_GetStringOK confirms the two ID fields read back as hex and other names are refused.
func TestBookmark_GetStringOK(t *testing.T) {

	bookmark := Bookmark{
		BookmarkID: objectID("111111111111111111111111"),
		UserID:     objectID("222222222222222222222222"),
		URL:        "https://example.com",
	}

	value, ok := bookmark.GetStringOK("bookmarkId")
	require.True(t, ok)
	require.Equal(t, "111111111111111111111111", value)

	value, ok = bookmark.GetStringOK("userId")
	require.True(t, ok)
	require.Equal(t, "222222222222222222222222", value)

	for _, name := range []string{"", "url", "BookmarkID", "userid", "unknown"} {
		value, ok := bookmark.GetStringOK(name)
		require.False(t, ok, "name %q", name)
		require.Empty(t, value, "name %q", name)
	}
}

// TestBookmark_SetString confirms ID fields accept only valid hex and unknown names are refused.
func TestBookmark_SetString(t *testing.T) {

	// check defines one SetString call and the IDs expected afterward
	check := func(caseName string, name string, value string, wantOK bool, wantBookmarkID string, wantUserID string) {
		t.Helper()
		t.Run(caseName, func(t *testing.T) {
			bookmark := Bookmark{
				BookmarkID: objectID("111111111111111111111111"),
				UserID:     objectID("222222222222222222222222"),
			}

			require.Equal(t, wantOK, bookmark.SetString(name, value))
			require.Equal(t, wantBookmarkID, bookmark.BookmarkID.Hex())
			require.Equal(t, wantUserID, bookmark.UserID.Hex())
		})
	}

	const original1 = "111111111111111111111111"
	const original2 = "222222222222222222222222"

	check("bookmarkId takes a valid hex value", "bookmarkId", "aaaaaaaaaaaaaaaaaaaaaaaa", true, "aaaaaaaaaaaaaaaaaaaaaaaa", original2)
	check("userId takes a valid hex value", "userId", "bbbbbbbbbbbbbbbbbbbbbbbb", true, original1, "bbbbbbbbbbbbbbbbbbbbbbbb")
	check("upper case hex is accepted and lower-cased", "userId", "ABCDEFABCDEFABCDEFABCDEF", true, original1, "abcdefabcdefabcdefabcdef")

	check("bookmarkId refuses an empty value", "bookmarkId", "", false, original1, original2)
	check("bookmarkId refuses a short value", "bookmarkId", "abc", false, original1, original2)
	check("bookmarkId refuses non-hex characters", "bookmarkId", "zzzzzzzzzzzzzzzzzzzzzzzz", false, original1, original2)
	check("userId refuses a value that is too long", "userId", "bbbbbbbbbbbbbbbbbbbbbbbbbb", false, original1, original2)
	check("userId refuses invalid UTF-8", "userId", "\xff\xfe\xfd", false, original1, original2)
	check("url is not settable as a string here", "url", "https://example.com", false, original1, original2)
	check("an unknown name is refused", "unknown", "aaaaaaaaaaaaaaaaaaaaaaaa", false, original1, original2)
	check("an empty name is refused", "", "aaaaaaaaaaaaaaaaaaaaaaaa", false, original1, original2)
}
