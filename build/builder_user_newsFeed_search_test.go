package build

import (
	"strconv"
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/stretchr/testify/require"
)

// newSearchTestPosts returns posts dated 1 to count, oldest first
func newSearchTestPosts(count int) []PostSearchResult {

	result := make([]PostSearchResult, 0, count)

	for index := 1; index <= count; index++ {
		result = append(result, PostSearchResult{URL: "https://example.com/" + strconv.Itoa(index), Date: int64(index)})
	}

	return result
}

// TestPageOfPosts_Pages confirms that every post appears once, newest first, and that the last page says so
func TestPageOfPosts_Pages(t *testing.T) {

	posts := newSearchTestPosts(searchPageSize*2 + 1)
	offset, dates := 0, make([]int64, 0, len(posts))

	for {
		page := pageOfPosts(posts, offset)

		for _, post := range page.Posts {
			dates = append(dates, post.Date)
		}

		if page.NextOffset == 0 {
			break
		}

		require.Greater(t, page.NextOffset, offset)
		offset = page.NextOffset
	}

	require.Len(t, dates, len(posts))

	for index, date := range dates {
		require.Equal(t, int64(len(posts)-index), date)
	}
}

// TestPageOfPosts_FullPage confirms that a page that holds every post has no next page
func TestPageOfPosts_FullPage(t *testing.T) {
	page := pageOfPosts(newSearchTestPosts(searchPageSize), 0)
	require.Len(t, page.Posts, searchPageSize)
	require.Zero(t, page.NextOffset)
}

// TestPageOfPosts_KeepsFirstCopy confirms that a post found twice is listed once, as it was found first
func TestPageOfPosts_KeepsFirstCopy(t *testing.T) {

	page := pageOfPosts([]PostSearchResult{
		{URL: "https://example.com/1", PageURL: "https://example.com/first", Date: 1},
		{URL: "https://example.com/1", Date: 1},
	}, 0)

	require.Len(t, page.Posts, 1)
	require.Equal(t, "https://example.com/first", page.Posts[0].PageURL)
}

// TestPageOfPosts_PastTheEnd confirms that an offset past the last post is an empty page
func TestPageOfPosts_PastTheEnd(t *testing.T) {
	page := pageOfPosts(newSearchTestPosts(3), 50)
	require.Empty(t, page.Posts)
	require.Zero(t, page.NextOffset)
}

// TestPageOfPosts_MaxOffset confirms that no page links past the deepest offset that a search allows
func TestPageOfPosts_MaxOffset(t *testing.T) {
	page := pageOfPosts(newSearchTestPosts(searchMaxOffset+100), searchMaxOffset)
	require.Len(t, page.Posts, searchPageSize)
	require.Zero(t, page.NextOffset)
}

// TestPostSearchResult_ZeroDocument confirms that a post that is not loaded yet reads as nil
func TestPostSearchResult_ZeroDocument(t *testing.T) {
	require.True(t, PostSearchResult{}.Document.IsNil())
	require.False(t, PostSearchResult{Document: streams.NewDocument(map[string]any{"id": "https://example.com/1"})}.Document.IsNil())
}
