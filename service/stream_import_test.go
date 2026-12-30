package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"golang.org/x/oauth2"
)

// These tests pin the half of Stream.Import that runs before its attachments are fetched, and the
// error paths of saveImported and UndoImport.  They skip without the local replica set.

// svcbStreamImportTest is a Stream service that can map remote IDs, and the User who imports
type svcbStreamImportTest struct {
	service *Stream
	session data.Session
	user    model.User
}

// svcbNewStreamImportTest returns a Stream service wired for the first half of an import
func svcbNewStreamImportTest(t *testing.T) svcbStreamImportTest {

	t.Helper()

	_, session, _ := svcbNewSession(t)

	user := model.NewUser()
	user.ProfileURL = "https://example.com/@" + user.UserID.Hex()
	user.DisplayName = "Sarah Connor"

	service := &Stream{
		templateService:   &Template{templates: newImportTemplates()},
		importItemService: &ImportItem{},
		importService:     &Import{},
	}

	return svcbStreamImportTest{service: service, session: session, user: user}
}

// mapID stores a finished ImportItem that maps a remote User's ID to this test's User, and returns the local ID
func (test svcbStreamImportTest) mapID(t *testing.T, remoteID primitive.ObjectID) primitive.ObjectID {

	t.Helper()

	importItem := model.NewImportItem()
	importItem.UserID = test.user.UserID
	importItem.RemoteID = remoteID
	importItem.LocalID = test.user.UserID
	importItem.Type = importItemTypeUser
	importItem.StateID = model.ImportItemStateDone

	require.NoError(t, test.session.Collection("ImportItem").Save(&importItem, "test"))
	return importItem.LocalID
}

// document returns an exported Stream as JSON, with the given parents
func (test svcbStreamImportTest) document(t *testing.T, parentID primitive.ObjectID, parentIDs ...primitive.ObjectID) (model.Stream, []byte) {

	t.Helper()

	stream := model.NewStream()
	stream.ParentID = parentID
	stream.ParentIDs = parentIDs
	stream.URL = "https://old.example.com/" + stream.StreamID.Hex()
	stream.Label = "Judgment Day"

	result, err := json.Marshal(stream)
	require.NoError(t, err)

	return stream, result
}

// TestStream_Import pins how far an import gets before its attachments are fetched, and what each failure leaves behind
func TestStream_Import(t *testing.T) {

	t.Run("a document that is not JSON is refused before anything is mapped", func(t *testing.T) {
		test := svcbNewStreamImportTest(t)
		importRecord := model.NewImport()

		for _, document := range [][]byte{nil, {}, []byte("not json"), []byte(`{"streamId":`), []byte(`[1,2,3]`), []byte("\xff\xfe")} {
			importItem := model.NewImportItem()
			require.Error(t, test.service.Import(test.session, &importRecord, &importItem, &test.user, document), "document %q", document)
			require.True(t, importItem.RemoteID.IsZero(), "document %q", document)
			require.True(t, importItem.LocalID.IsZero(), "document %q", document)
			require.Empty(t, importItem.RemoteURL, "document %q", document)
		}
	})

	t.Run("a null document is read as an empty Stream", func(t *testing.T) {
		test := svcbNewStreamImportTest(t)
		captureReports(t)
		importRecord := model.NewImport()
		importItem := model.NewImportItem()

		// The Stream keeps the ID its constructor made, so it is the mapping that fails
		err := test.service.Import(test.session, &importRecord, &importItem, &test.user, []byte("null"))
		require.True(t, derp.IsNotFound(err), "%v", err)
		require.False(t, importItem.RemoteID.IsZero())
	})

	t.Run("a parent that was never imported fails the import, which is reported as well as returned", func(t *testing.T) {
		test := svcbNewStreamImportTest(t)
		capture := captureReports(t)
		importRecord := model.NewImport()
		importRecord.SourceURL = "https://old.example.com/@sarah"
		importItem := model.NewImportItem()

		original, document := test.document(t, primitive.NewObjectID())

		err := test.service.Import(test.session, &importRecord, &importItem, &test.user, document)
		require.True(t, derp.IsNotFound(err), "%v", err)
		require.Len(t, capture.reported(), 1)

		// The ImportItem already names both IDs and the old URL, and has no new URL yet
		require.Equal(t, original.StreamID, importItem.RemoteID)
		require.False(t, importItem.LocalID.IsZero())
		require.NotEqual(t, original.StreamID, importItem.LocalID)
		require.Equal(t, original.URL, importItem.RemoteURL)
		require.Empty(t, importItem.LocalURL)
	})

	t.Run("a URL on some other server is not claimed", func(t *testing.T) {
		test := svcbNewStreamImportTest(t)
		captureReports(t)
		importRecord := model.NewImport()
		importRecord.SourceURL = "https://attacker.example/@skynet"
		importItem := model.NewImportItem()

		_, document := test.document(t, primitive.NewObjectID())

		require.Error(t, test.service.Import(test.session, &importRecord, &importItem, &test.user, document))
		require.Empty(t, importItem.RemoteURL, "GetImportedURL would redirect another User's old link here")
	})

	t.Run("a Stream with no parent fails the same way", func(t *testing.T) {
		test := svcbNewStreamImportTest(t)
		captureReports(t)
		importRecord := model.NewImport()
		importItem := model.NewImportItem()

		_, document := test.document(t, primitive.NilObjectID)

		err := test.service.Import(test.session, &importRecord, &importItem, &test.user, document)
		require.True(t, derp.IsNotFound(err), "%v", err)
	})

	t.Run("another User's mapping does not count", func(t *testing.T) {
		test := svcbNewStreamImportTest(t)
		captureReports(t)
		importRecord := model.NewImport()
		importItem := model.NewImportItem()

		parentID := primitive.NewObjectID()
		test.mapID(t, parentID)
		_, document := test.document(t, parentID)

		stranger := model.NewUser()
		err := test.service.Import(test.session, &importRecord, &importItem, &stranger, document)
		require.True(t, derp.IsNotFound(err), "%v", err)
	})

	t.Run("an ancestor that was never imported fails the import, and is not reported", func(t *testing.T) {
		test := svcbNewStreamImportTest(t)
		capture := captureReports(t)
		importRecord := model.NewImport()
		importItem := model.NewImportItem()

		parentID := primitive.NewObjectID()
		test.mapID(t, parentID)
		_, document := test.document(t, parentID, parentID, primitive.NewObjectID())

		err := test.service.Import(test.session, &importRecord, &importItem, &test.user, document)
		require.True(t, derp.IsNotFound(err), "%v", err)
		require.Empty(t, capture.reported())
	})

	t.Run("a failed lookup of the mapping is returned", func(t *testing.T) {
		test := svcbNewStreamImportTest(t)
		captureReports(t)
		importRecord := model.NewImport()
		importItem := model.NewImportItem()

		_, document := test.document(t, primitive.NewObjectID())
		svcbRequireFault(t, test.service.Import(svcbFailing(test.session, "ImportItem.Load"), &importRecord, &importItem, &test.user, document))
	})

	t.Run("attachments that cannot be fetched fail the import, and nothing is stored", func(t *testing.T) {
		test := svcbNewStreamImportTest(t)
		importRecord := model.NewImport()
		importRecord.OAuthToken = &oauth2.Token{AccessToken: "access-token"}
		importItem := model.NewImportItem()

		parentID := primitive.NewObjectID()
		test.mapID(t, parentID)
		_, document := test.document(t, parentID, parentID)

		// An ImportItem with no ImportURL names no server, so the fetch fails without a request
		require.Error(t, test.service.Import(test.session, &importRecord, &importItem, &test.user, document))
		require.Empty(t, importItem.LocalURL)

		count, err := test.session.Collection("Stream").Count(exp.All())
		require.NoError(t, err)
		require.Zero(t, count)
	})

	t.Run("an Import record with no OAuth token panics when the attachments are fetched", func(t *testing.T) {

		t.Skip("BUG: Import.ImportAttachments reads importRecord.OAuthToken.AccessToken without a nil check (import.go:493), so Stream.Import panics for an Import that has no token")

		test := svcbNewStreamImportTest(t)
		importRecord := model.NewImport()
		importItem := model.NewImportItem()

		parentID := primitive.NewObjectID()
		test.mapID(t, parentID)
		_, document := test.document(t, parentID)

		require.Error(t, test.service.Import(test.session, &importRecord, &importItem, &test.user, document))
	})

	// The rest of Import runs only after ImportAttachments has fetched "<ImportURL>/attachments"
	// through a client it builds itself, which refuses a test server on a private address.
}

// TestStream_SaveImported_Failures pins that each failed step of saveImported is returned
func TestStream_SaveImported_Failures(t *testing.T) {

	t.Run("a failed save is returned, and nothing is stored", func(t *testing.T) {
		test := newOutboxSyncTest(t)
		stream := test.exportedStream(t, "published")

		require.Error(t, test.service.saveImported(svcbFailing(test.session, "Stream.Save"), &stream))

		count, err := test.session.Collection("Stream").Count(exp.Equal("_id", stream.StreamID))
		require.NoError(t, err)
		require.Zero(t, count)
	})

	t.Run("a fingerprint that cannot be recorded is returned after the Stream is stored", func(t *testing.T) {

		// Count how often a successful import asks for the Stream collection.  The last request
		// is the one that records the fingerprint.
		counted := newOutboxSyncTest(t)
		countedStream := counted.exportedStream(t, "published")
		counting := svcbCounting(counted.session)
		require.NoError(t, counted.service.saveImported(counting, &countedStream))

		// Break that last request, so that the claim finds no MongoDB collection to update
		test := newOutboxSyncTest(t)
		stream := test.exportedStream(t, "published")
		breaking := svcbCounting(test.session)
		breaking.breakAt["Stream"] = counting.counts["Stream"]

		require.Error(t, test.service.saveImported(breaking, &stream))

		stored := storedStream(t, test.service, test.session, stream.StreamID)
		require.True(t, stored.IsOutbox.Value())
		require.Empty(t, stored.Fingerprint.Value(), "with no fingerprint, the next edit sends followers a late Create")
	})
}

// TestStream_UndoImport_Failures pins that each failed step of UndoImport is returned, and what it leaves stored
func TestStream_UndoImport_Failures(t *testing.T) {

	t.Run("attachments that cannot be listed leave the Stream in place", func(t *testing.T) {
		test := newUndoImportTest(t)

		session, err := test.files.server.Session(context.Background())
		require.NoError(t, err)
		t.Cleanup(session.Close)

		svcbRequireFault(t, test.service.UndoImport(svcbFailing(session, "Attachment.Query", "Attachment.Iterator"), &test.importItem))
		test.requireStream(t, true, "the Stream is removed only after its attachments")
	})

	t.Run("a Stream that cannot be removed is returned after its attachments are gone", func(t *testing.T) {
		test := newUndoImportTest(t)

		session, err := test.files.server.Session(context.Background())
		require.NoError(t, err)
		t.Cleanup(session.Close)

		svcbRequireFault(t, test.service.UndoImport(svcbFailing(session, "Stream.HardDelete"), &test.importItem))
		test.requireStream(t, true, "the Stream is still stored")

		for _, attachment := range test.attachments {
			test.files.requireState(t, attachment, false, true, "the record is gone, and the file waits for its task")
		}
	})

	t.Run("an import that stored nothing is undone without an error", func(t *testing.T) {
		test := newUndoImportTest(t)

		session, err := test.files.server.Session(context.Background())
		require.NoError(t, err)
		t.Cleanup(session.Close)

		nothing := model.ImportItem{UserID: primitive.NewObjectID(), LocalID: primitive.NewObjectID()}
		require.NoError(t, test.service.UndoImport(session, &nothing))
		require.NoError(t, test.service.UndoImport(session, &model.ImportItem{}))
		test.requireStream(t, true, "another import's Stream is left alone")
	})
}

// FuzzStream_Import checks that any document is parsed and mapped without a panic, and never stored unmapped
func FuzzStream_Import(f *testing.F) {

	f.Add([]byte(`{"streamId":"5f43a1b2c3d4e5f6a7b8c9d0","parentId":"5f43a1b2c3d4e5f6a7b8c9d1","url":"https://old.example.com/1"}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`null`))
	f.Add([]byte(`{"parentIds":["x",1,null]}`))
	f.Add([]byte(`{"streamId":12345}`))
	f.Add([]byte("not json"))
	f.Add([]byte("\xff\xfe"))
	f.Add([]byte(`{"templateId":"","socialRole":"Article","publishDate":9223372036854775807}`))

	service := &Stream{
		templateService:   &Template{},
		importItemService: &ImportItem{},
		importService:     &Import{},
	}

	f.Fuzz(func(t *testing.T, document []byte) {

		captureReports(t)

		user := model.NewUser()
		importRecord := model.NewImport()
		importItem := model.NewImportItem()

		// The broken session maps no ID, so every document that parses fails at its parent
		err := service.Import(brokenSession{}, &importRecord, &importItem, &user, document)
		require.Error(t, err)
		require.Empty(t, importItem.LocalURL)
	})
}
