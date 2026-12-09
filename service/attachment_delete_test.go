package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/data"
	"github.com/benpate/mediaserver"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// deleteFixture is an Attachment service over the replica set and an in-memory media server
type deleteFixture struct {
	service   *Attachment
	server    data.Server
	originals afero.Fs
}

// newDeleteFixture returns an Attachment service whose stored files the test can inspect
func newDeleteFixture(t *testing.T) deleteFixture {
	t.Helper()

	server, _ := newReplicaSetSession(t)
	originals := afero.NewMemMapFs()

	working := mediaserver.NewWorkingDirectory(t.TempDir(), time.Minute, 10)
	t.Cleanup(working.Close)

	service := NewAttachment()
	service.hostname = "site.example"
	service.mediaServer = mediaserver.New(originals, afero.NewMemMapFs(), working)

	return deleteFixture{service: &service, server: server, originals: originals}
}

// store saves one Attachment on the object, with a stored file, and returns it
func (fixture deleteFixture) store(t *testing.T, objectID primitive.ObjectID) model.Attachment {
	t.Helper()

	session, err := fixture.server.Session(context.Background())
	require.NoError(t, err)
	t.Cleanup(session.Close)

	attachment := model.NewAttachment(model.AttachmentObjectTypeStream, objectID)
	attachment.Category = "audio"
	attachment.Original = "track.mp3"
	require.NoError(t, session.Collection("Attachment").Save(&attachment, "seed"))
	require.NoError(t, afero.WriteFile(fixture.originals, attachment.AttachmentID.Hex(), []byte("file bytes"), 0600))

	return attachment
}

// requireState asserts whether a live record holds the ID, and whether its file is stored
func (fixture deleteFixture) requireState(t *testing.T, attachment model.Attachment, live bool, stored bool, message string) {
	t.Helper()

	session, err := fixture.server.Session(context.Background())
	require.NoError(t, err)
	defer session.Close()

	loaded := model.NewAttachment("", primitive.NilObjectID)
	err = fixture.service.LoadByID(session, attachment.ObjectType, attachment.ObjectID, attachment.AttachmentID, &loaded)
	require.Equal(t, live, err == nil, "record: %s", message)

	exists, err := afero.Exists(fixture.originals, attachment.AttachmentID.Hex())
	require.NoError(t, err)
	require.Equal(t, stored, exists, "file: %s", message)
}

// TestAttachment_Delete_QueuesTheFileRemoval deletes the record at once, and leaves the file to
// one queued task that names the Attachment
func TestAttachment_Delete_QueuesTheFileRemoval(t *testing.T) {

	fixture := newDeleteFixture(t)
	attachment := fixture.store(t, primitive.NewObjectID())

	// A session whose published tasks are spooled, as inside a transaction
	tasks := postcommit.NewTasks()
	session, err := fixture.server.Session(postcommit.WithContext(context.Background(), tasks))
	require.NoError(t, err)
	t.Cleanup(session.Close)

	require.NoError(t, fixture.service.Delete(session, &attachment, "test"))
	fixture.requireState(t, attachment, false, true, "the record goes, and the file waits for the task")

	spooled := tasks.Drain()
	require.Len(t, spooled, 1)
	require.Equal(t, TaskDeleteAttachmentFiles, spooled[0].Name)
	require.Equal(t, "site.example", spooled[0].Arguments.GetString("hostname"))
	require.Equal(t, attachment.AttachmentID.Hex(), spooled[0].Arguments.GetString("attachmentId"))
	require.Equal(t, "DeleteAttachmentFiles:"+attachment.AttachmentID.Hex(), spooled[0].Signature)

	// Running the task removes the file, and running it again is not an error
	require.NoError(t, fixture.service.DeleteFiles(session, attachment.AttachmentID))
	fixture.requireState(t, attachment, false, false, "the task removes the file")
	require.NoError(t, fixture.service.DeleteFiles(session, attachment.AttachmentID))
}

// TestAttachment_Delete_RollbackKeepsTheFiles deletes every Attachment on an object inside a
// transaction that then fails, and finds every record and every file still in place
func TestAttachment_Delete_RollbackKeepsTheFiles(t *testing.T) {

	fixture := newDeleteFixture(t)
	objectID := primitive.NewObjectID()
	attachments := []model.Attachment{fixture.store(t, objectID), fixture.store(t, objectID), fixture.store(t, objectID)}

	failure := errors.New("the connection closed")

	// A nil queue: a task published in spite of the rollback would have nowhere to go, so the
	// files are the evidence
	_, err := postcommit.WithTransaction(context.Background(), fixture.server, nil, func(session data.Session) (any, error) {

		if err := fixture.service.DeleteAll(session, model.AttachmentObjectTypeStream, objectID, "test"); err != nil {
			return nil, err
		}

		// Inside the transaction, the records are gone
		count, err := fixture.service.CountByCategory(session, model.AttachmentObjectTypeStream, objectID, "")
		require.NoError(t, err)
		require.Zero(t, count)

		return nil, failure
	})

	require.ErrorIs(t, err, failure)

	for _, attachment := range attachments {
		fixture.requireState(t, attachment, true, true, "a rolled-back delete restores the record and never touched the file")
	}
}

// TestAttachment_DeleteFiles_KeepsALiveAttachment removes nothing while a live record holds the ID
func TestAttachment_DeleteFiles_KeepsALiveAttachment(t *testing.T) {

	fixture := newDeleteFixture(t)
	attachment := fixture.store(t, primitive.NewObjectID())

	session, err := fixture.server.Session(context.Background())
	require.NoError(t, err)
	t.Cleanup(session.Close)

	require.NoError(t, fixture.service.DeleteFiles(session, attachment.AttachmentID))
	fixture.requireState(t, attachment, true, true, "a live Attachment keeps its file")
}

// TestAttachment_DeleteFiles_NeverStored succeeds for an ID that has no record and no file
func TestAttachment_DeleteFiles_NeverStored(t *testing.T) {

	fixture := newDeleteFixture(t)

	session, err := fixture.server.Session(context.Background())
	require.NoError(t, err)
	t.Cleanup(session.Close)

	require.NoError(t, fixture.service.DeleteFiles(session, primitive.NewObjectID()))
}
