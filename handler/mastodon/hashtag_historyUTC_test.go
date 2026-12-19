package mastodon

import (
	"strconv"
	"testing"
	"time"

	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// TestHashtagHistory_ServerBehindUTC counts an evening post on a server behind UTC under the right day
func TestHashtagHistory_ServerBehindUTC(t *testing.T) {

	// 9pm on 17 December, five hours behind UTC, is already 02:00 on 18 December in UTC
	newYork := time.FixedZone("UTC-5", -5*60*60)
	now := time.Date(2026, time.December, 17, 21, 0, 0, 0, newYork)

	// A post at 8:30pm local time, which is 01:30 on 18 December in UTC
	statuses := []object.Status{{
		CreatedAt: time.Date(2026, time.December, 17, 20, 30, 0, 0, newYork).UTC().Format(time.RFC3339Nano),
		Account:   object.Account{URL: "https://example.com/@alice"},
	}}

	history := hashtagHistory(statuses, now, 7)

	require.Equal(t, "1", history[0].Uses, "the evening post belongs to today, in UTC")
	require.Equal(t, "1", history[0].Accounts)

	todayUTC := time.Date(2026, time.December, 18, 0, 0, 0, 0, time.UTC)
	require.Equal(t, todayUTC.Unix(), mustParseInt(t, history[0].Day), "today is the UTC day")
}

// mustParseInt reads a history day, which Mastodon sends as a string of Unix seconds
func mustParseInt(t *testing.T, value string) int64 {

	t.Helper()

	seconds, err := strconv.ParseInt(value, 10, 64)
	require.NoError(t, err)

	return seconds
}
