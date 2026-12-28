package service

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/datetime"
	"github.com/stretchr/testify/require"
)

// TestContentFingerprint pins what counts as authored: each authored field moves the hash, and nothing else does
func TestContentFingerprint(t *testing.T) {

	start := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

	original := func() model.Stream {
		stream := model.NewStream()
		stream.Label = "Title"
		stream.Summary = "Summary"
		stream.Content = model.Content{Raw: "first version", HTML: "<p>first version</p>"}
		stream.IconURL = "https://example.test/icon.webp"
		stream.Location.Name = "Town Hall"
		stream.Location.Formatted = "1 Main Street"
		stream.StartDate = datetime.DateTime{Time: start}
		stream.EndDate = datetime.DateTime{Time: start.Add(time.Hour)}
		return stream
	}

	fingerprint := func(stream model.Stream) string {
		result, err := contentFingerprint(&stream)
		require.NoError(t, err)
		require.NotEmpty(t, result)
		return result
	}

	baseline := fingerprint(original())

	authored := map[string]func(stream *model.Stream){
		"title":         func(stream *model.Stream) { stream.Label = "New title" },
		"summary":       func(stream *model.Stream) { stream.Summary = "New summary" },
		"body":          func(stream *model.Stream) { stream.Content.Raw = "second version" },
		"icon":          func(stream *model.Stream) { stream.IconURL = "https://example.test/new-icon.webp" },
		"place name":    func(stream *model.Stream) { stream.Location.Name = "Library" },
		"place address": func(stream *model.Stream) { stream.Location.Formatted = "2 Main Street" },
		"start date":    func(stream *model.Stream) { stream.StartDate = datetime.DateTime{Time: start.Add(time.Minute)} },
		"end date":      func(stream *model.Stream) { stream.EndDate = datetime.DateTime{} },
		"sensitive":     func(stream *model.Stream) { stream.Sensitive = true },
	}

	for name, edit := range authored {
		t.Run("authored "+name, func(t *testing.T) {
			stream := original()
			edit(&stream)
			require.NotEqual(t, baseline, fingerprint(stream))
		})
	}

	notAuthored := map[string]func(stream *model.Stream){
		"rendered html":  func(stream *model.Stream) { stream.Content.HTML = "<p>first version, linkified</p>" },
		"geocoding":      func(stream *model.Stream) { stream.Location.Latitude, stream.Location.Longitude = 40.0, -105.0 },
		"parsed address": func(stream *model.Stream) { stream.Location.Locality = "Springfield" },
		"counters":       func(stream *model.Stream) { stream.LikeCount, stream.ReplyCount = 5, 2 },
		"tags":           func(stream *model.Stream) { stream.Tags = model.TagList{{Name: "#news"}} },
		"data":           func(stream *model.Stream) { stream.Data = map[string]any{"stylesheet": "body{}"} },
		"banner": func(stream *model.Stream) {
			stream.Data = map[string]any{"bannerUrl": "https://example.test/banner.webp"}
		},
		"reply policy": func(stream *model.Stream) { stream.ReplyPolicy = model.ReplyPolicyNobody },
		"sub-second": func(stream *model.Stream) {
			stream.StartDate = datetime.DateTime{Time: start.Add(123 * time.Millisecond)}
		},
	}

	for name, change := range notAuthored {
		t.Run("not authored "+name, func(t *testing.T) {
			stream := original()
			change(&stream)
			require.Equal(t, baseline, fingerprint(stream))
		})
	}
}

// TestContentFingerprint_UnchangedForExistingStreams pins the hash of a Stream that is not Sensitive, so
// adding the Sensitive field dated no edit on Streams fingerprinted before it existed
func TestContentFingerprint_UnchangedForExistingStreams(t *testing.T) {

	stream := model.NewStream()
	stream.Label = "Title"

	before, err := fingerprint("Title", "", "", "", "", "", int64(0), int64(0))
	require.NoError(t, err)

	after, err := contentFingerprint(&stream)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

// TestDateEdit pins when a new fingerprint dates an edit: only a change on a Stream that was already in the outbox
func TestDateEdit(t *testing.T) {

	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

	// published returns a Stream loaded from the outbox, holding the given fingerprint
	published := func(fingerprint string) model.Stream {
		stream := model.NewStream()
		stream.IsOutbox.Set(true)
		stream.IsOutbox.Reset()
		stream.ContentFingerprint = fingerprint
		return stream
	}

	t.Run("changed", func(t *testing.T) {
		stream := published("before")
		dateEdit(&stream, "after", now)
		require.Equal(t, now.Unix(), stream.EditDate)
		require.Equal(t, "after", stream.ContentFingerprint)
	})

	t.Run("unchanged", func(t *testing.T) {
		stream := published("same")
		dateEdit(&stream, "same", now)
		require.Zero(t, stream.EditDate)
	})

	t.Run("unchanged keeps an earlier edit", func(t *testing.T) {
		stream := published("same")
		stream.EditDate = now.Add(-time.Hour).Unix()
		dateEdit(&stream, "same", now)
		require.Equal(t, now.Add(-time.Hour).Unix(), stream.EditDate)
	})

	t.Run("saved before fingerprints existed", func(t *testing.T) {
		stream := published("")
		dateEdit(&stream, "after", now)
		require.Zero(t, stream.EditDate)
		require.Equal(t, "after", stream.ContentFingerprint, "the first save records a fingerprint to compare against")
	})

	t.Run("entering the outbox", func(t *testing.T) {
		stream := model.NewStream()
		stream.IsOutbox.Set(true)
		stream.ContentFingerprint = "from an earlier publication"
		dateEdit(&stream, "after", now)
		require.Zero(t, stream.EditDate)
		require.Equal(t, "after", stream.ContentFingerprint)
	})
}
