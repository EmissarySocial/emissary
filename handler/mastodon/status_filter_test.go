package mastodon

import (
	"errors"
	"strconv"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// TestStatusFilter confirms the exclude_replies and only_media filters
func TestStatusFilter(t *testing.T) {

	plain := object.Status{ID: "plain"}
	withMedia := object.Status{ID: "media", MediaAttachments: []object.MediaAttachment{{ID: "m"}}}
	replyToOther := object.Status{ID: "reply-other", InReplyToID: "p", InReplyToAccountID: "someone-else"}
	replyToSelf := object.Status{ID: "reply-self", InReplyToID: "p", InReplyToAccountID: "me"}
	replyUnknown := object.Status{ID: "reply-unknown", InReplyToID: "p"}

	noFilter := statusFilter(false, false, "me")
	require.True(t, noFilter(plain))
	require.True(t, noFilter(replyToOther))

	noReplies := statusFilter(true, false, "me")
	require.True(t, noReplies(plain))
	require.False(t, noReplies(replyToOther), "a reply to someone else is excluded")
	require.True(t, noReplies(replyToSelf), "a reply to your own post stays in")
	require.False(t, noReplies(replyUnknown), "a reply whose author is unknown counts as a reply to someone else")

	mediaOnly := statusFilter(false, true, "me")
	require.True(t, mediaOnly(withMedia))
	require.False(t, mediaOnly(plain))
}

// TestCollectFiltered confirms a page is filled from several batches, and stops when posts run out
func TestCollectFiltered(t *testing.T) {

	// 10 posts, newest first (createDate 10 down to 1); only the even ones pass
	all := []model.Stream{}

	for date := int64(10); date >= 1; date-- {
		post := model.NewStream()
		post.CreateDate = date
		all = append(all, post)
	}

	fetchCalls := 0
	batchSize := 3 // a real fetch asks for exactly the page limit

	fetch := func(before int64) ([]model.Stream, error) {

		fetchCalls++
		batch := []model.Stream{}

		for _, post := range all {
			if (before == 0 || post.CreateDate < before) && len(batch) < batchSize {
				batch = append(batch, post)
			}
		}

		return batch, nil
	}

	convert := func(streams []model.Stream) []object.Status {

		statuses := make([]object.Status, len(streams))

		for index, stream := range streams {
			statuses[index] = object.Status{ID: string(rune('a' + stream.CreateDate))}
			if stream.CreateDate%2 == 0 {
				statuses[index].MediaAttachments = []object.MediaAttachment{{ID: "m"}}
			}
		}

		return statuses
	}

	keep := statusFilter(false, true, "me")

	streams, statuses, err := collectFiltered(3, fetch, convert, keep)
	require.NoError(t, err)
	require.Len(t, statuses, 3, "keeps reading batches until the page is full")
	require.Equal(t, []int64{10, 8, 6}, []int64{streams[0].CreateDate, streams[1].CreateDate, streams[2].CreateDate}, "newest first, in step with the statuses")

	fetchCalls = 0
	batchSize = 10
	streams, _, err = collectFiltered(10, fetch, convert, keep)
	require.NoError(t, err)
	require.Len(t, streams, 5, "returns every post that passes when fewer than a page exist")
	require.Equal(t, 2, fetchCalls, "reads until a batch comes back empty")
}

// TestStatusFilter_Combinations covers both filters at once, and an owner whose ID is unknown
func TestStatusFilter_Combinations(t *testing.T) {

	media := []object.MediaAttachment{{ID: "m"}}

	check := func(name string, keep func(object.Status) bool, status object.Status, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, keep(status))
		})
	}

	both := statusFilter(true, true, "me")

	check("with both filters, a plain post with media stays", both, object.Status{MediaAttachments: media}, true)
	check("with both filters, a reply with media is dropped", both, object.Status{MediaAttachments: media, InReplyToID: "p", InReplyToAccountID: "you"}, false)
	check("with both filters, a reply to the owner with media stays", both, object.Status{MediaAttachments: media, InReplyToID: "p", InReplyToAccountID: "me"}, true)
	check("with both filters, a reply to the owner without media is dropped", both, object.Status{InReplyToID: "p", InReplyToAccountID: "me"}, false)
	check("an empty media list counts as no media", statusFilter(false, true, "me"), object.Status{MediaAttachments: []object.MediaAttachment{}}, false)
	check("a reply author with no reply ID is not a reply", statusFilter(true, false, "me"), object.Status{InReplyToAccountID: "you"}, true)
	check("owner IDs are compared by case", statusFilter(true, false, "me"), object.Status{InReplyToID: "p", InReplyToAccountID: "ME"}, false)

	// With no owner ID, a reply whose author is unknown matches the blank owner and stays in
	check("a blank owner keeps a reply whose author is unknown", statusFilter(true, false, ""), object.Status{InReplyToID: "p"}, true)
	check("a blank owner drops a reply to a known author", statusFilter(true, false, ""), object.Status{InReplyToID: "p", InReplyToAccountID: "you"}, false)
}

// TestCollectFiltered_Limits covers the limits and failures that end the read early
func TestCollectFiltered_Limits(t *testing.T) {

	// newBatch returns `count` posts, the newest created at `newest`
	newBatch := func(newest int64, count int) []model.Stream {

		batch := make([]model.Stream, count)

		for index := range batch {
			batch[index] = model.NewStream()
			batch[index].CreateDate = newest - int64(index)
		}

		return batch
	}

	// convert names each status by its creation date
	convert := func(streams []model.Stream) []object.Status {

		statuses := make([]object.Status, len(streams))

		for index, stream := range streams {
			statuses[index] = object.Status{ID: strconv.FormatInt(stream.CreateDate, 10)}
		}

		return statuses
	}

	keepAll := func(object.Status) bool { return true }
	keepNone := func(object.Status) bool { return false }

	t.Run("a fetch error ends the read with nothing", func(t *testing.T) {

		failure := errors.New("database is down")
		streams, statuses, err := collectFiltered(5, func(int64) ([]model.Stream, error) { return nil, failure }, convert, keepAll)

		require.ErrorIs(t, err, failure)
		require.Nil(t, streams)
		require.Nil(t, statuses)
	})

	t.Run("an error on a later batch discards what was kept", func(t *testing.T) {

		calls := 0
		fetch := func(int64) ([]model.Stream, error) {
			calls++
			if calls == 2 {
				return nil, errors.New("database is down")
			}
			return newBatch(100, 2), nil
		}

		streams, statuses, err := collectFiltered(2, fetch, convert, keepNone)

		require.Error(t, err)
		require.Nil(t, streams)
		require.Nil(t, statuses)
	})

	checkNeverFetches := func(name string, limit int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			fetch := func(int64) ([]model.Stream, error) {
				t.Fatal("nothing should be read")
				return nil, nil
			}

			streams, statuses, err := collectFiltered(limit, fetch, convert, keepAll)

			require.NoError(t, err)
			require.Equal(t, []model.Stream{}, streams)
			require.Equal(t, []object.Status{}, statuses)
		})
	}

	checkNeverFetches("a limit of zero reads nothing", 0)
	checkNeverFetches("a negative limit reads nothing", -1)

	t.Run("no posts at all yield empty lists after one read", func(t *testing.T) {

		calls := 0
		streams, statuses, err := collectFiltered(5, func(int64) ([]model.Stream, error) { calls++; return nil, nil }, convert, keepAll)

		require.NoError(t, err)
		require.Equal(t, 1, calls)
		require.Empty(t, streams)
		require.Empty(t, statuses)
	})

	t.Run("a short batch ends the read", func(t *testing.T) {

		calls := 0
		streams, statuses, err := collectFiltered(5, func(int64) ([]model.Stream, error) { calls++; return newBatch(100, 4), nil }, convert, keepNone)

		require.NoError(t, err)
		require.Equal(t, 1, calls)
		require.Empty(t, streams)
		require.Empty(t, statuses)
	})

	t.Run("the read gives up after four full batches that all fail the filter", func(t *testing.T) {

		befores := []int64{}
		fetch := func(before int64) ([]model.Stream, error) {
			befores = append(befores, before)
			newest := int64(100)
			if before > 0 {
				newest = before - 1
			}
			return newBatch(newest, 3), nil
		}

		streams, statuses, err := collectFiltered(3, fetch, convert, keepNone)

		require.NoError(t, err)
		require.Empty(t, streams)
		require.Empty(t, statuses)
		require.Equal(t, []int64{0, 98, 95, 92}, befores, "each read asks for posts older than the last one seen")
		require.Len(t, befores, filterMaxRounds)
	})

	t.Run("a batch larger than the limit is cut to the limit", func(t *testing.T) {

		calls := 0
		streams, statuses, err := collectFiltered(2, func(int64) ([]model.Stream, error) { calls++; return newBatch(100, 5), nil }, convert, keepAll)

		require.NoError(t, err)
		require.Equal(t, 1, calls)
		require.Equal(t, []string{"100", "99"}, []string{statuses[0].ID, statuses[1].ID})
		require.Len(t, statuses, 2)
		require.Equal(t, []int64{100, 99}, []int64{streams[0].CreateDate, streams[1].CreateDate})
	})

	t.Run("posts kept from two batches stay newest first", func(t *testing.T) {

		keepEven := func(status object.Status) bool {
			number, _ := strconv.Atoi(status.ID)
			return number%2 == 0
		}

		fetch := func(before int64) ([]model.Stream, error) {
			if before == 0 {
				return newBatch(100, 3), nil
			}
			return newBatch(before-1, 3), nil
		}

		streams, statuses, err := collectFiltered(3, fetch, convert, keepEven)

		require.NoError(t, err)
		require.Len(t, streams, 3)
		require.Equal(t, []string{"100", "98", "96"}, []string{statuses[0].ID, statuses[1].ID, statuses[2].ID})
	})

	// convert always returns one status per post. A shorter list would index past its end, so that
	// case is not fed in here: the only callers pass tootStream-based converters that keep the length.
}
