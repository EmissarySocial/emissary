package ascache

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// failingClient is an origin that answers every Load with the provided error code, counting calls
type failingClient struct {
	countingClient
	code int
}

// Load records the call and fails, or succeeds once code is cleared
func (client *failingClient) Load(uri string, options ...any) (streams.Document, error) {

	if client.code == 0 {
		return client.countingClient.Load(uri, options...)
	}

	client.calls++
	return streams.NilDocument(), derp.Internal("test.failingClient", "origin failed", derp.WithCode(client.code))
}

// newFailingTestClient returns a cache Client with a FailureMemo, in front of a failing origin
func newFailingTestClient(code int) (*Client, *failingClient, *FailureMemo) {

	origin := &failingClient{countingClient: countingClient{maxAge: 3600}, code: code}
	memo := NewFailureMemo(time.Minute)
	client := New(origin, nil, newFakeServer(), "Application", primitive.NilObjectID, "test.example", WithFailureMemo(memo))

	return client, origin, memo
}

// TestFailureMemo_Window confirms a failure is remembered for the window, then forgotten
func TestFailureMemo_Window(t *testing.T) {

	now := time.Now()
	memo := NewFailureMemo(time.Minute)
	memo.now = func() time.Time { return now }

	memo.remember("https://down.example/1")
	require.True(t, memo.failedRecently("https://down.example/1"))
	require.False(t, memo.failedRecently("https://down.example/2"))

	now = now.Add(2 * time.Minute)
	require.False(t, memo.failedRecently("https://down.example/1"))
}

// TestFailureMemo_Limit confirms a full memo drops expired entries before it grows
func TestFailureMemo_Limit(t *testing.T) {

	now := time.Now()
	memo := NewFailureMemo(time.Minute)
	memo.now = func() time.Time { return now }

	for index := range failureMemoLimit {
		memo.until[string(rune(index))] = now.Add(-time.Second)
	}

	memo.remember("https://down.example/1")
	require.Len(t, memo.until, 1)
}

// TestFailureMemo_FullMemoKeepsEntriesForAKnownURL never empties a full memo to remember a URL it already holds
func TestFailureMemo_FullMemoKeepsEntriesForAKnownURL(t *testing.T) {

	memo := NewFailureMemo(time.Hour)

	for index := range failureMemoLimit {
		memo.remember("https://remote.example/" + strconv.Itoa(index))
	}

	// Remembering a URL already held moves its window and keeps everything else
	memo.remember("https://remote.example/0")

	require.Len(t, memo.until, failureMemoLimit)
	require.True(t, memo.failedRecently("https://remote.example/9999"))
}

// TestClient_Load_ServerFailureIsRemembered confirms a 502 origin is contacted once per window
func TestClient_Load_ServerFailureIsRemembered(t *testing.T) {

	client, origin, _ := newFailingTestClient(http.StatusBadGateway)

	for range 5 {
		_, err := client.Load("https://down.example/post")
		require.Error(t, err)
		require.Equal(t, http.StatusBadGateway, derp.ErrorCode(err))
	}

	require.Equal(t, 1, origin.calls)
}

// TestClient_Load_ForbiddenIsRemembered confirms a server that refuses us is contacted once per window
func TestClient_Load_ForbiddenIsRemembered(t *testing.T) {

	client, origin, _ := newFailingTestClient(http.StatusForbidden)

	for range 5 {
		_, err := client.Load("https://blocking.example/@alice")
		require.Error(t, err)
	}

	require.Equal(t, 1, origin.calls)
}

// TestClient_Load_NotFoundIsNotRemembered confirms a 4xx answer is never treated as an outage
func TestClient_Load_NotFoundIsNotRemembered(t *testing.T) {

	client, origin, memo := newFailingTestClient(http.StatusNotFound)

	for range 3 {
		_, err := client.Load("https://up.example/missing")
		require.Error(t, err)
	}

	require.Equal(t, 3, origin.calls)
	require.False(t, memo.failedRecently("https://up.example/missing"))
}

// TestClient_Load_ForcedReloadRetries confirms a forced reload still reaches a failed origin, and a success clears it
func TestClient_Load_ForcedReloadRetries(t *testing.T) {

	client, origin, memo := newFailingTestClient(http.StatusBadGateway)

	_, err := client.Load("https://down.example/post")
	require.Error(t, err)

	origin.code = 0
	_, err = client.Load("https://down.example/post", WithWriteOnly(), WithMinAge(0))
	require.NoError(t, err)

	require.Equal(t, 2, origin.calls)
	require.False(t, memo.failedRecently("https://down.example/post"))
}

// toolsClock is a settable clock for a FailureMemo
type toolsClock struct {
	now time.Time
}

// toolsNewMemo returns a FailureMemo with the given window, driven by a clock the test can move
func toolsNewMemo(window time.Duration) (*FailureMemo, *toolsClock) {

	clock := &toolsClock{now: time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)}
	memo := NewFailureMemo(window)
	memo.now = func() time.Time { return clock.now }

	return memo, clock
}

// TestNewFailureMemo pins the empty map, the window, and the real clock of a new memo
func TestNewFailureMemo(t *testing.T) {

	memo := NewFailureMemo(90 * time.Second)

	require.NotNil(t, memo.until)
	require.Empty(t, memo.until)
	require.Equal(t, 90*time.Second, memo.window)
	require.WithinDuration(t, time.Now(), memo.now(), time.Second)

	// Two memos share nothing
	other := NewFailureMemo(time.Second)
	other.remember("https://down.example/1")
	require.Empty(t, memo.until)
}

// TestFailureMemo_failedRecently pins the edges of the window
func TestFailureMemo_failedRecently(t *testing.T) {

	const url = "https://down.example/1"

	t.Run("a URL never remembered has not failed", func(t *testing.T) {
		memo, _ := toolsNewMemo(time.Minute)
		require.False(t, memo.failedRecently(url))
		require.False(t, memo.failedRecently(""))
	})

	t.Run("a failure lasts through the last instant of its window", func(t *testing.T) {
		memo, clock := toolsNewMemo(time.Minute)
		memo.remember(url)

		clock.now = clock.now.Add(time.Minute)
		require.True(t, memo.failedRecently(url))
		require.Contains(t, memo.until, url)
	})

	t.Run("a failure ends one nanosecond past its window, and is dropped", func(t *testing.T) {
		memo, clock := toolsNewMemo(time.Minute)
		memo.remember(url)

		clock.now = clock.now.Add(time.Minute + time.Nanosecond)
		require.False(t, memo.failedRecently(url))
		require.NotContains(t, memo.until, url)
	})

	t.Run("a clock that runs backwards keeps the failure", func(t *testing.T) {
		memo, clock := toolsNewMemo(time.Minute)
		memo.remember(url)

		clock.now = clock.now.Add(-24 * time.Hour)
		require.True(t, memo.failedRecently(url))
	})

	t.Run("a zero window still fails at the instant it was remembered", func(t *testing.T) {
		memo, clock := toolsNewMemo(0)
		memo.remember(url)
		require.True(t, memo.failedRecently(url))

		clock.now = clock.now.Add(time.Nanosecond)
		require.False(t, memo.failedRecently(url))
	})

	t.Run("a negative window never reports a failure", func(t *testing.T) {
		memo, _ := toolsNewMemo(-time.Minute)
		memo.remember(url)
		require.False(t, memo.failedRecently(url))
		require.Empty(t, memo.until)
	})

	t.Run("URLs are compared whole and case sensitively", func(t *testing.T) {
		memo, _ := toolsNewMemo(time.Minute)
		memo.remember(url)

		require.False(t, memo.failedRecently(url+"/"))
		require.False(t, memo.failedRecently("https://DOWN.example/1"))
		require.False(t, memo.failedRecently(url+"#fragment"))
	})

	t.Run("the empty URL can be remembered", func(t *testing.T) {
		memo, _ := toolsNewMemo(time.Minute)
		memo.remember("")
		require.True(t, memo.failedRecently(""))
	})
}

// TestFailureMemo_remember pins the window restart and the three outcomes of a full memo
func TestFailureMemo_remember(t *testing.T) {

	const url = "https://down.example/1"

	t.Run("remembering again restarts the window", func(t *testing.T) {
		memo, clock := toolsNewMemo(time.Minute)
		memo.remember(url)

		clock.now = clock.now.Add(50 * time.Second)
		memo.remember(url)
		require.Len(t, memo.until, 1)

		clock.now = clock.now.Add(50 * time.Second)
		require.True(t, memo.failedRecently(url))
	})

	// fill puts live and expired entries into the memo, bypassing remember
	fill := func(memo *FailureMemo, clock *toolsClock, live int, expired int) {
		for index := range live {
			memo.until["live-"+strconv.Itoa(index)] = clock.now.Add(time.Hour)
		}

		for index := range expired {
			memo.until["expired-"+strconv.Itoa(index)] = clock.now.Add(-time.Second)
		}
	}

	t.Run("one entry below the limit nothing is dropped", func(t *testing.T) {
		memo, clock := toolsNewMemo(time.Minute)
		fill(memo, clock, failureMemoLimit-2, 1)

		memo.remember(url)

		require.Len(t, memo.until, failureMemoLimit)
		require.Contains(t, memo.until, "expired-0")
	})

	t.Run("at the limit, expired entries are dropped and live ones kept", func(t *testing.T) {
		memo, clock := toolsNewMemo(time.Minute)
		fill(memo, clock, failureMemoLimit-3, 3)

		memo.remember(url)

		require.Len(t, memo.until, failureMemoLimit-2)
		require.NotContains(t, memo.until, "expired-0")
		require.True(t, memo.failedRecently("live-0"))
		require.True(t, memo.failedRecently(url))
	})

	t.Run("at the limit with nothing expired, every entry is dropped", func(t *testing.T) {
		memo, clock := toolsNewMemo(time.Minute)
		fill(memo, clock, failureMemoLimit, 0)

		memo.remember(url)

		require.Len(t, memo.until, 1)
		require.True(t, memo.failedRecently(url))
		require.False(t, memo.failedRecently("live-0"))
	})

	t.Run("at the limit, remembering a known URL still drops every entry", func(t *testing.T) {
		// Looks wrong: nothing new is added, yet 9,999 live failures are forgotten (failureMemo.go:59)
		memo, clock := toolsNewMemo(time.Minute)
		fill(memo, clock, failureMemoLimit, 0)

		memo.remember("live-0")

		require.Len(t, memo.until, 1)
		require.True(t, memo.failedRecently("live-0"))
	})

	t.Run("an entry that expires at this instant counts as live", func(t *testing.T) {
		memo, clock := toolsNewMemo(time.Minute)

		for index := range failureMemoLimit {
			memo.until["edge-"+strconv.Itoa(index)] = clock.now
		}

		memo.remember(url)

		require.Len(t, memo.until, 1, "nothing had expired, so the memo started over")
	})
}

// TestFailureMemo_forget pins that forgetting removes one URL and tolerates an unknown one
func TestFailureMemo_forget(t *testing.T) {

	memo, _ := toolsNewMemo(time.Minute)
	memo.remember("https://down.example/1")
	memo.remember("https://down.example/2")

	memo.forget("https://down.example/1")
	require.False(t, memo.failedRecently("https://down.example/1"))
	require.True(t, memo.failedRecently("https://down.example/2"))

	memo.forget("https://down.example/1")
	memo.forget("https://never.example/")
	memo.forget("")
	require.Len(t, memo.until, 1)
}

// TestFailureMemo_ZeroValue remembers and forgets failures in a FailureMemo made without NewFailureMemo,
// instead of panicking on its missing clock and map
func TestFailureMemo_ZeroValue(t *testing.T) {

	memo := &FailureMemo{window: time.Minute}

	require.NotPanics(t, func() {
		require.False(t, memo.failedRecently("https://remote.example/@alice"))
		memo.remember("https://remote.example/@alice")
	})

	require.True(t, memo.failedRecently("https://remote.example/@alice"))

	memo.forget("https://remote.example/@alice")
	require.False(t, memo.failedRecently("https://remote.example/@alice"))
}

// TestFailureMemo_Concurrent runs every method from many goroutines, for the race detector
func TestFailureMemo_Concurrent(t *testing.T) {

	memo := NewFailureMemo(time.Minute)

	var group sync.WaitGroup

	for worker := range 16 {
		group.Add(1)

		go func() {
			defer group.Done()

			for index := range 500 {
				url := "https://down.example/" + strconv.Itoa((worker+index)%20)
				memo.remember(url)
				memo.failedRecently(url)

				if index%3 == 0 {
					memo.forget(url)
				}
			}
		}()
	}

	group.Wait()

	memo.mutex.Lock()
	defer memo.mutex.Unlock()
	require.LessOrEqual(t, len(memo.until), 20)
}

// TestIsRememberedFailure pins which fetch errors are worth remembering
func TestIsRememberedFailure(t *testing.T) {

	// check defines one case
	check := func(name string, err error, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, isRememberedFailure(err))
		})
	}

	check("a 500 is remembered", derp.Internal("test", "x"), true)
	check("a 502 is remembered", derp.BadGateway("test", "x"), true)
	check("a 599 is remembered", derp.Internal("test", "x", derp.WithCode(599)), true)
	check("a code past the HTTP range is remembered", derp.Internal("test", "x", derp.WithCode(99999)), true)
	check("a 403 is remembered", derp.Forbidden("test", "x"), true)
	check("a code of zero is remembered", derp.Internal("test", "x", derp.WithCode(0)), true)
	check("a plain error counts as a 500", errors.New("connection refused"), true)
	check("a context deadline counts as a 500", context.DeadlineExceeded, true)
	check("a wrapped 502 keeps its code", derp.Wrap(derp.BadGateway("test", "x"), "outer", "wrapped"), true)

	check("a 404 is not remembered", derp.NotFound("test", "x"), false)
	check("a 410 is not remembered", derp.Gone("test", "x"), false)
	check("a 401 is not remembered", derp.Unauthorized("test", "x"), false)
	check("a 400 is not remembered", derp.BadRequest("test", "x"), false)
	check("a 429 is not remembered", derp.Internal("test", "x", derp.WithCode(http.StatusTooManyRequests)), false)
	check("a 499 is not remembered", derp.Internal("test", "x", derp.WithCode(499)), false)
	check("a 200 is not remembered", derp.Internal("test", "x", derp.WithCode(http.StatusOK)), false)
	check("a negative code is not remembered", derp.Internal("test", "x", derp.WithCode(-1)), false)
	check("a wrapped 404 keeps its code", derp.Wrap(derp.NotFound("test", "x"), "outer", "wrapped"), false)

	// A nil error has code zero, which reads as a network failure. Load never passes one.
	check("a nil error is remembered", nil, true)
}

// FuzzFailureMemo replays a fuzzed series of operations against a plain map and compares the two
func FuzzFailureMemo(f *testing.F) {

	f.Add([]byte{0, 1, 2, 3}, int64(time.Minute))
	f.Add([]byte{0, 0, 0, 3, 3, 3, 1, 1, 1}, int64(0))
	f.Add([]byte{4, 8, 12, 255, 3, 7, 11, 2}, int64(-time.Second))
	f.Add([]byte{}, int64(time.Hour))

	f.Fuzz(func(t *testing.T, steps []byte, window int64) {

		memo, clock := toolsNewMemo(time.Duration(window))
		model := make(map[string]time.Time)

		for _, step := range steps {

			url := "https://down.example/" + strconv.Itoa(int(step>>2)%8)

			switch step % 4 {

			case 0:
				memo.remember(url)
				model[url] = clock.now.Add(time.Duration(window))

			case 1:
				memo.forget(url)
				delete(model, url)

			case 2:
				clock.now = clock.now.Add(time.Duration(step) * time.Second)

			case 3:
				until, found := model[url]
				want := found && !clock.now.After(until)

				if found && !want {
					delete(model, url)
				}

				require.Equal(t, want, memo.failedRecently(url), "url %q", url)
			}

			require.LessOrEqual(t, len(memo.until), len(model))
		}
	})
}
