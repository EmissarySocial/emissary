package service

import (
	"testing"
	"time"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestIsPastPollHorizon pins which polled documents are too old to be added to a newsfeed
func TestIsPastPollHorizon(t *testing.T) {

	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	horizon := now.Add(-NewsItemPollHorizon)

	// check confirms the verdict for one document
	check := func(name string, document streams.Document, expected bool) {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, IsPastPollHorizon(document, now))
		})
	}

	// published returns a document with the given published date
	published := func(date string) streams.Document {
		return streams.NewDocument(map[string]any{
			vocab.PropertyID:        "https://example.com/notes/1",
			vocab.PropertyPublished: date,
		})
	}

	check("an undated document is not judged", streams.NewDocument(map[string]any{vocab.PropertyID: "https://example.com/notes/1"}), false)
	check("a nil document is not judged", streams.NilDocument(), false)
	check("an unreadable date is not judged", published("last Tuesday"), false)
	check("an empty date is not judged", published(""), false)
	check("a post published now is kept", published(now.Format(time.RFC3339)), false)
	check("a post published in the future is kept", published(now.AddDate(1, 0, 0).Format(time.RFC3339)), false)
	check("a post one second inside the horizon is kept", published(horizon.Add(time.Second).Format(time.RFC3339)), false)
	check("a post on the horizon is kept", published(horizon.Format(time.RFC3339)), false)
	check("a post one second past the horizon is left out", published(horizon.Add(-time.Second).Format(time.RFC3339)), true)
	check("a post from years ago is left out", published("2009-01-03T18:15:05Z"), true)
	check("a post dated at the Unix epoch is left out", published("1970-01-01T00:00:00Z"), true)
	check("another time zone is compared as an instant", published(horizon.Add(-time.Minute).In(time.FixedZone("UTC+14", 14*60*60)).Format(time.RFC3339)), true)
}
