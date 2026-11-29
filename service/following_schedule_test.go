package service

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"

	"github.com/stretchr/testify/require"
)

// TestFollowingBackoff pins the exponential ladder that keeps a permanently-broken Following
// from being re-polled every sweep. The original `2 ^ exponent` was Go's XOR operator rather
// than a power, which produced 3, 0, 1, 6, 7, 4, 5, 10 minutes -- note the ZERO at two
// consecutive failures, which re-polled the record immediately (BUG-148).
func TestFollowingBackoff(t *testing.T) {

	// The documented ladder: 1m, 2m, 4m ... 256m, indexed by consecutive error count.
	expected := map[int]time.Duration{
		1: 1 * time.Minute,
		2: 2 * time.Minute,
		3: 4 * time.Minute,
		4: 8 * time.Minute,
		5: 16 * time.Minute,
		6: 32 * time.Minute,
		7: 64 * time.Minute,
		8: 128 * time.Minute,
		9: 256 * time.Minute,
	}

	for errorCount, want := range expected {
		require.Equal(t, want, followingBackoff(errorCount), "errorCount %d", errorCount)
	}

	// Every failure past the cap holds at 256 minutes, which is just over the four-hour
	// PollFollowing-Index sweep -- so a permanent failure is skipped by most sweeps.
	require.Equal(t, 256*time.Minute, followingBackoff(10))
	require.Equal(t, 256*time.Minute, followingBackoff(100))
	require.Equal(t, 256*time.Minute, followingBackoff(1_000_000))

	// RULE: No backoff is ever zero. A zero makes the record immediately pollable again,
	// which is the exact retry loop this function exists to prevent.
	for errorCount := -1000; errorCount < 1000; errorCount++ {
		require.Positive(t, followingBackoff(errorCount), "errorCount %d", errorCount)
	}

	// A shift by a negative count panics in Go, so a non-positive ErrorCount (never produced
	// by SetStatusFailure, but reachable from a hand-edited record) must clamp rather than crash.
	// Reaching these assertions at all is the proof that it did not panic.
	require.Equal(t, 1*time.Minute, followingBackoff(0))
	require.Equal(t, 1*time.Minute, followingBackoff(-1))

	// The ladder never decreases, at any input
	previous := followingBackoff(-5)
	for errorCount := -5; errorCount < 50; errorCount++ {
		current := followingBackoff(errorCount)
		require.GreaterOrEqual(t, current, previous, "errorCount %d went backwards", errorCount)
		previous = current
	}
}

// TestNextPollDate pins the cadence half of the polling schedule. This is the date that both
// poll outcomes now write, and it is the ONLY thing standing between a Following and being
// re-selected by every four-hour PollFollowing-Index sweep (BUG-148).
func TestNextPollDate(t *testing.T) {

	const hour = int64(60 * 60)
	lastPolled := int64(1_700_000_000)

	// A polled feed is read once a day
	polled := &model.Following{Method: model.FollowingMethodPoll}
	require.Equal(t, lastPolled+(24*hour), nextPollDate(polled, lastPolled))

	// An ActivityPub Following is read every 30 days, because its posts arrive through the inbox
	activityPub := &model.Following{Method: model.FollowingMethodActivityPub}
	require.Equal(t, lastPolled+(30*24*hour), nextPollDate(activityPub, lastPolled))

	// RULE: A missing or unknown method is polled daily.  A zero interval would schedule the
	// next poll in the PAST, putting the record in every single sweep.
	for _, method := range []string{"", "UNKNOWN", "activitypub", " ACTIVITYPUB"} {
		following := &model.Following{Method: method}
		require.Equal(t, lastPolled+(24*hour), nextPollDate(following, lastPolled), "method %q", method)
	}

	// A new Following has no method yet, and is still scheduled
	newFollowing := model.NewFollowing()
	require.Equal(t, lastPolled+(24*hour), nextPollDate(&newFollowing, lastPolled))

	// A zero "lastPolled" (a Following that has never been polled) is handled, not special-cased
	require.Equal(t, 24*hour, nextPollDate(polled, 0))
}

// TestPollHours pins the two intervals, and that neither can be zero or negative
func TestPollHours(t *testing.T) {

	require.Equal(t, int64(720), pollHours(model.FollowingMethodActivityPub))
	require.Equal(t, int64(24), pollHours(model.FollowingMethodPoll))
	require.Equal(t, int64(24), pollHours(""))

	for _, method := range []string{"", model.FollowingMethodPoll, model.FollowingMethodActivityPub, "UNKNOWN"} {
		require.Positive(t, pollHours(method), "method %q", method)
	}
}
