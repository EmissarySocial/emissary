package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestMastodonDate confirms dates render in UTC with three fractional digits and a "Z" suffix.
func TestMastodonDate(t *testing.T) {

	// check defines one time and the string it formats to
	check := func(name string, input time.Time, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, MastodonDate(input))
		})
	}

	newYork := time.FixedZone("EST", -5*60*60)

	check("the Unix epoch", time.Unix(0, 0), "1970-01-01T00:00:00.000Z")
	check("a UTC time keeps its milliseconds", time.Date(2024, 2, 29, 23, 59, 59, 123_000_000, time.UTC), "2024-02-29T23:59:59.123Z")
	check("sub-millisecond precision is truncated, not rounded", time.Date(2024, 1, 1, 0, 0, 0, 999_999_999, time.UTC), "2024-01-01T00:00:00.999Z")
	check("a zoned time is converted to UTC", time.Date(2024, 12, 31, 22, 0, 0, 0, newYork), "2025-01-01T03:00:00.000Z")
	check("the zero time", time.Time{}, "0001-01-01T00:00:00.000Z")
	check("a time before the epoch", time.Unix(-1, 0), "1969-12-31T23:59:59.000Z")
	check("a five-digit year", time.Date(12345, 1, 1, 0, 0, 0, 0, time.UTC), "12345-01-01T00:00:00.000Z")
}

// TestMastodonDate_RoundTrip confirms the output parses back to the same instant, to the millisecond.
func TestMastodonDate_RoundTrip(t *testing.T) {

	original := time.Date(2026, 7, 4, 12, 30, 45, 678_000_000, time.UTC)

	parsed, err := time.Parse(mastodonDateFormat, MastodonDate(original))

	require.NoError(t, err)
	require.True(t, original.Equal(parsed))
}

// FuzzMastodonDate confirms any Unix timestamp formats without panic into a "Z"-suffixed string.
func FuzzMastodonDate(f *testing.F) {

	f.Add(int64(0), int64(0))
	f.Add(int64(-1), int64(999_999_999))
	f.Add(int64(1_700_000_000), int64(123_000_000))
	f.Add(int64(1<<62), int64(-1))

	f.Fuzz(func(t *testing.T, seconds int64, nanos int64) {
		result := MastodonDate(time.Unix(seconds, nanos))

		if len(result) < len("2006-01-02T15:04:05.000Z") {
			t.Fatalf("date %q is shorter than the format allows", result)
		}

		if result[len(result)-1] != 'Z' {
			t.Fatalf("date %q does not end in Z", result)
		}
	})
}
