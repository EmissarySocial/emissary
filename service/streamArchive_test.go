package service

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/derp/reporters"
	"github.com/benpate/exp"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
)

// TestStreamArchive_Create_FirstBuildReportsNothing confirms that building an archive that never existed
// reports nothing and leaves a readable ZIP (BUG-005905).
func TestStreamArchive_Create_FirstBuildReportsNothing(t *testing.T) {

	reporter := captureStreamArchiveReports(t)
	stream := model.NewStream()
	service := StreamArchive{exportCache: afero.NewMemMapFs()}

	require.NoError(t, service.Create(newEmptySession(t), &stream, StreamArchiveOptions{Token: "FULL-ALBUM"}))
	require.Empty(t, reporter.errors, "a first build has nothing to clean up, and nothing to report")

	requireReadableArchive(t, service.exportCache, service.filename(stream.StreamID, "FULL-ALBUM"))

	exists, ready := service.Exists(stream.StreamID, "FULL-ALBUM")
	require.True(t, exists)
	require.True(t, ready)
}

// TestStreamArchive_Create_ReplacesAnEarlierArchive confirms that a rebuild replaces whatever an earlier
// build left at the same name, without removing it first.
func TestStreamArchive_Create_ReplacesAnEarlierArchive(t *testing.T) {

	reporter := captureStreamArchiveReports(t)
	stream := model.NewStream()
	service := StreamArchive{exportCache: afero.NewMemMapFs()}
	filename := service.filename(stream.StreamID, "FULL-ALBUM")

	// A leftover from a crashed build, much longer than the empty ZIP that replaces it
	require.NoError(t, afero.WriteFile(service.exportCache, filename, bytes.Repeat([]byte("leftover"), 1000), 0600))

	require.NoError(t, service.Create(newEmptySession(t), &stream, StreamArchiveOptions{Token: "FULL-ALBUM"}))
	require.Empty(t, reporter.errors)
	requireReadableArchive(t, service.exportCache, filename)
}

// TestStreamArchive_Create_FailedBuildClosesBeforeRemoving confirms that a failed build closes its file
// before removing it, because a remote (S3) cache uploads at Close and would restore a removed file.
func TestStreamArchive_Create_FailedBuildClosesBeforeRemoving(t *testing.T) {

	reporter := captureStreamArchiveReports(t)
	stream := model.NewStream()
	cache := &eventFs{Fs: afero.NewMemMapFs()}
	service := StreamArchive{streamService: &Stream{}, exportCache: cache}

	// Depth 1 lists the Stream's children, which this session cannot do
	err := service.Create(failingListSession{}, &stream, StreamArchiveOptions{Token: "FULL-ALBUM", Depth: 1})

	require.Error(t, err)
	require.Equal(t, []string{"close", "remove"}, cache.events)
	require.Empty(t, reporter.errors)

	exists, _ := service.Exists(stream.StreamID, "FULL-ALBUM")
	require.False(t, exists, "a failed build must leave nothing to serve")
}

// TestStreamArchive_Create_FailedUploadIsAnError confirms that an archive whose Close fails is a failed
// build, and is removed, because a remote (S3) cache uploads the file at Close.
func TestStreamArchive_Create_FailedUploadIsAnError(t *testing.T) {

	reporter := captureStreamArchiveReports(t)
	stream := model.NewStream()
	cache := &eventFs{Fs: afero.NewMemMapFs(), failClose: true}
	service := StreamArchive{exportCache: cache}

	require.Error(t, service.Create(newEmptySession(t), &stream, StreamArchiveOptions{Token: "FULL-ALBUM"}))
	require.Equal(t, []string{"close", "remove"}, cache.events)
	require.Empty(t, reporter.errors, "the failure is returned, not reported")

	exists, _ := service.Exists(stream.StreamID, "FULL-ALBUM")
	require.False(t, exists)
}

// TestStreamArchive_Create_CleanupIgnoresAFileAlreadyGone confirms that a failed build whose file is
// already gone reports nothing, in the shape afero-s3 answers a Remove of a missing key.
func TestStreamArchive_Create_CleanupIgnoresAFileAlreadyGone(t *testing.T) {

	reporter := captureStreamArchiveReports(t)
	stream := model.NewStream()
	cache := &eventFs{Fs: afero.NewMemMapFs(), removeErr: &os.PathError{Op: "stat", Path: "exports/archive.zip", Err: os.ErrNotExist}}
	service := StreamArchive{streamService: &Stream{}, exportCache: cache}

	require.Error(t, service.Create(failingListSession{}, &stream, StreamArchiveOptions{Token: "FULL-ALBUM", Depth: 1}))
	require.Empty(t, reporter.errors)
}

// TestStreamArchive_Create_CleanupReportsAFailedRemove confirms that a failed build whose file cannot be
// removed reports why, with a location.
func TestStreamArchive_Create_CleanupReportsAFailedRemove(t *testing.T) {

	reporter := captureStreamArchiveReports(t)
	stream := model.NewStream()
	cache := &eventFs{Fs: afero.NewMemMapFs(), removeErr: &os.PathError{Op: "remove", Path: "exports/archive.zip", Err: os.ErrPermission}}
	service := StreamArchive{streamService: &Stream{}, exportCache: cache}

	require.Error(t, service.Create(failingListSession{}, &stream, StreamArchiveOptions{Token: "FULL-ALBUM", Depth: 1}))

	require.Len(t, reporter.errors, 1)
	require.Equal(t, "service.StreamArchive.removeArchive", derp.Location(reporter.errors[0]))
	require.True(t, errors.Is(reporter.errors[0], os.ErrPermission), "the report keeps the reason the removal failed")
}

/******************************************
 * Helpers
 ******************************************/

// captureStreamArchiveReports sends every derp.Report to the returned reporter until the test ends.
func captureStreamArchiveReports(t *testing.T) *capturingReporter {
	t.Helper()

	reporter := &capturingReporter{}
	derp.SetReporters(reporter)
	t.Cleanup(func() { derp.SetReporters(reporters.JSON{}) })

	return reporter
}

// requireReadableArchive fails the test unless filename holds a complete ZIP archive.
func requireReadableArchive(t *testing.T, cache afero.Fs, filename string) {
	t.Helper()

	content, err := afero.ReadFile(cache, filename)
	require.NoError(t, err)

	_, err = zip.NewReader(bytes.NewReader(content), int64(len(content)))
	require.NoError(t, err, "the export cache must hold a complete ZIP archive")
}

// failingListSession is a data.Session whose every collection fails to list its records.
type failingListSession struct{}

// Collection returns a collection that fails to list its records.
func (session failingListSession) Collection(_ string) data.Collection {
	return failingListCollection{}
}

// Context returns a background context.
func (session failingListSession) Context() context.Context {
	return context.Background()
}

// Close does nothing.
func (session failingListSession) Close() {}

// failingListCollection is a data.Collection whose Iterator always fails.
type failingListCollection struct {
	data.Collection
}

// Iterator always fails with an internal error.
func (collection failingListCollection) Iterator(_ exp.Expression, _ ...option.Option) (data.Iterator, error) {
	return nil, derp.Internal("service.failingListCollection.Iterator", "Synthetic failure")
}

// eventFs wraps an afero.Fs to record the order of file closes and removals, and can make either fail.
type eventFs struct {
	afero.Fs
	lock      sync.Mutex
	events    []string // "close" or "remove", in the order they happened
	failClose bool     // if TRUE, then every Close returns an error
	removeErr error    // if set, then Remove returns it without removing anything
}

// Create creates a file in the wrapped filesystem, whose Close is recorded.
func (fs *eventFs) Create(name string) (afero.File, error) {

	file, err := fs.Fs.Create(name)

	if err != nil {
		return nil, err
	}

	return eventFile{File: file, fs: fs}, nil
}

// Remove records the removal, then removes the file or returns removeErr.
func (fs *eventFs) Remove(name string) error {

	fs.record("remove")

	if fs.removeErr != nil {
		return fs.removeErr
	}

	return fs.Fs.Remove(name)
}

// record appends one event.
func (fs *eventFs) record(event string) {
	fs.lock.Lock()
	defer fs.lock.Unlock()
	fs.events = append(fs.events, event)
}

// eventFile is a file created through an eventFs.
type eventFile struct {
	afero.File
	fs *eventFs // the filesystem that records this file's Close
}

// Close records the call, closes the wrapped file, and fails when the filesystem says to.
func (file eventFile) Close() error {

	file.fs.record("close")

	if err := file.File.Close(); err != nil {
		return err
	}

	if file.fs.failClose {
		return derp.Internal("service.eventFile.Close", "Simulated failure while uploading file")
	}

	return nil
}
