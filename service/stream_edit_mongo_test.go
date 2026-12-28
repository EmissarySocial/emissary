package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestStream_Save_DatesAnEdit saves a published Stream through every kind of change, and reads
// each result back as another server would, to pin which saves date an edit (BUG-004375)
func TestStream_Save_DatesAnEdit(t *testing.T) {

	test := newOutboxSyncTest(t)

	stream := test.newStream("default")
	stream.Content = model.Content{Raw: "first version"}
	require.NoError(t, test.service.Publish(test.session, &test.author, &stream, "published", false))

	// Publishing is not an edit, and records what the author wrote
	stored := storedStream(t, test.service, test.session, stream.StreamID)
	require.Zero(t, stored.EditDate)
	require.NotEmpty(t, stored.ContentFingerprint)

	// A refreshed counter is not an edit
	stored.LikeCount = 3
	require.NoError(t, test.service.SaveWithoutOutbox(test.session, &stored, "like counted"))
	stored = storedStream(t, test.service, test.session, stream.StreamID)
	require.Zero(t, stored.EditDate)

	// A new title is
	stored.Label = "Rise of the Machines"
	require.NoError(t, test.service.Save(test.session, &stored, "title edited"))
	stored = storedStream(t, test.service, test.session, stream.StreamID)
	require.Positive(t, stored.EditDate)

	// A new icon is too
	stored.EditDate = 0
	stored.IconURL = "https://example.test/icon.webp"
	require.NoError(t, test.service.Save(test.session, &stored, "icon changed"))
	stored = storedStream(t, test.service, test.session, stream.StreamID)
	require.Positive(t, stored.EditDate)

	// A new attachment is not, because attachments are stored outside the Stream and never read by a save
	stored.EditDate = 0
	attachment := model.NewAttachment(model.AttachmentObjectTypeStream, stream.StreamID)
	require.NoError(t, test.session.Collection("Attachment").Save(&attachment, "photo added"))
	require.NoError(t, test.service.Save(test.session, &stored, "photo added"))
	stored = storedStream(t, test.service, test.session, stream.StreamID)
	require.Zero(t, stored.EditDate)

	// Saving again with nothing changed is not an edit
	stored.EditDate = 0
	require.NoError(t, test.service.Save(test.session, &stored, "saved again"))
	stored = storedStream(t, test.service, test.session, stream.StreamID)
	require.Zero(t, stored.EditDate)
}

// TestStream_Save_FirstSaveAfterUpgradeIsNoEdit saves a published Stream stored before content
// fingerprints existed, which records one and dates nothing
func TestStream_Save_FirstSaveAfterUpgradeIsNoEdit(t *testing.T) {

	test := newOutboxSyncTest(t)

	stream := test.newStream("default")
	require.NoError(t, test.service.Publish(test.session, &test.author, &stream, "published", false))

	// Remove the fingerprint, as a Stream saved by an older release has none
	stored := storedStream(t, test.service, test.session, stream.StreamID)
	stored.ContentFingerprint = ""
	require.NoError(t, test.session.Collection("Stream").Save(&stored, "older release"))

	// The first save after the upgrade cannot tell what changed, so it only records
	stored = storedStream(t, test.service, test.session, stream.StreamID)
	stored.Label = "Changed before the upgrade, or now"
	require.NoError(t, test.service.Save(test.session, &stored, "first save after upgrade"))

	stored = storedStream(t, test.service, test.session, stream.StreamID)
	require.Zero(t, stored.EditDate)
	require.NotEmpty(t, stored.ContentFingerprint)
}
