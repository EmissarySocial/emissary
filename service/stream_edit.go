package service

import (
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/datetime"
	"github.com/benpate/derp"
)

// calcEditDate fingerprints what the author wrote on a Stream in the outbox, and dates an edit
// when that fingerprint changes on a Stream that was already in the outbox
func calcEditDate(stream *model.Stream, now time.Time) error {

	const location = "service.calcEditDate"

	// RULE: Only a Stream in the outbox is fingerprinted, because only a published Stream can be edited
	if stream.IsOutbox.IsFalse() {
		return nil
	}

	contentHash, err := contentFingerprint(stream)

	if err != nil {
		return derp.Wrap(err, location, "Calculating content fingerprint", stream.StreamID)
	}

	dateEdit(stream, contentHash, now)
	return nil
}

// contentFingerprint returns a hash of what the author wrote on a Stream.  A change to anything
// else (counters, sharing, tags, geocoding, attachments, data) is never an edit.
func contentFingerprint(stream *model.Stream) (string, error) {

	// RULE: The place is what the author typed.  Geocoding fills in the rest later, which is not an edit.
	values := []any{
		stream.Label,
		stream.Summary,
		stream.Content.Raw,
		stream.IconURL,
		stream.Location.Name,
		stream.Location.Formatted,
		unixSeconds(stream.StartDate),
		unixSeconds(stream.EndDate),
	}

	// RULE: Sensitive is hashed only when set, so every fingerprint stored before it existed still matches
	if stream.Sensitive {
		values = append(values, "sensitive")
	}

	return fingerprint(values...)
}

// dateEdit stores a Stream's new content fingerprint, and dates an edit when it differs from the
// fingerprint that the Stream held in the outbox
func dateEdit(stream *model.Stream, contentHash string, now time.Time) {

	previous := stream.ContentFingerprint
	stream.ContentFingerprint = contentHash

	// RULE: A Stream entering the outbox is being published, not edited
	if !stream.IsOutbox.Original() {
		return
	}

	// RULE: A Stream saved before fingerprints existed has nothing to compare against
	if previous == "" {
		return
	}

	if previous == contentHash {
		return
	}

	stream.EditDate = now.Unix()
}

// unixSeconds returns a date in whole seconds, because the database keeps only milliseconds and a
// reloaded date must hash as it did before, or 0 for no date
func unixSeconds(value datetime.DateTime) int64 {

	if value.IsZero() {
		return 0
	}

	return value.Unix()
}
