package service

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"sync"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/counter"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/mediaserver"
	"github.com/benpate/rosetta/list"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/turbine/queue"
	"github.com/rs/zerolog/log"
	"github.com/spf13/afero"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// streamArchiveLock serializes archive creation, so that two workers never build the same archive at once
var streamArchiveLock sync.Mutex

// StreamArchive defines a service that manages all content streamArchives created and imported by Users.
type StreamArchive struct {
	streamService     *Stream
	attachmentService *Attachment
	mediaserver       mediaserver.MediaServer
	exportCache       afero.Fs
	host              string

	queue *queue.Queue
}

// NewStreamArchive returns a fully initialized StreamArchive service
func NewStreamArchive() StreamArchive {
	return StreamArchive{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *StreamArchive) Refresh(factory *Factory) {
	service.streamService = factory.Stream()
	service.attachmentService = factory.Attachment()
	service.mediaserver = factory.MediaServer()
	service.exportCache = factory.exportCache
	service.queue = factory.Queue()
	service.host = factory.Host()
}

// Close stops any background processes controlled by this service
func (service *StreamArchive) Close() {
	// Nothin to do here.
}

/******************************************
 * CRUD Methods
 ******************************************/

// Exists returns TRUE if the specified ZIP archive exists in the export cache.
// This duplicates and extends the standard afero Exists() method by ALSO checking
// if the file has a ZERO length.  This happens on AWS when multiple requests are made
// while the file is still being written
func (service *StreamArchive) Exists(streamID primitive.ObjectID, token string) (bool, bool) {

	// Look for the file in the export cache
	filename := service.filename(streamID, token)
	fileInfo, err := service.exportCache.Stat(filename)

	if err != nil {
		return false, false
	}

	if fileInfo.Size() == 0 {
		return true, false
	}

	return true, true
}

// ExistsTemp returns TRUE if a tempfile archive exists in the export cache
func (service *StreamArchive) ExistsTemp(streamID primitive.ObjectID, token string) bool {

	// Look for the file in the export cache
	filename := service.filename(streamID, token) + ".tmp"
	exists, _ := afero.Exists(service.exportCache, filename)
	return exists
}

// Create makes a ZIP archive of a stream (and potentially its descendants)
// and saves it to the export cache
func (service *StreamArchive) Create(session data.Session, stream *model.Stream, options StreamArchiveOptions) error {

	const location = "service.StreamArchive.Create"

	filename := service.filename(stream.StreamID, options.Token)
	log.Trace().Str("location", location).Str("filename", filename).Msg("Started method. Waiting for lock...")

	// WriteLock for write operations - there can be only one.
	streamArchiveLock.Lock()
	defer streamArchiveLock.Unlock()

	log.Trace().Str("location", location).Str("filename", filename).Msg("Creating ZIP file in export cache...")

	// Create a new file in the export cache.  This replaces any archive an earlier build left behind.
	file, err := service.exportCache.Create(filename)

	if err != nil {
		return derp.Wrap(err, location, "Opening file", filename)
	}

	log.Trace().Str("location", location).Str("filename", filename).Msg("Writing to ZIP file in export cache...")

	// RULE: Remove a failed archive only after it is closed. A remote (S3) cache uploads at Close,
	// so a removal before then is undone by the upload, and a partial archive is served as complete.
	if err := service.writeArchive(session, file, stream, options); err != nil {
		service.removeArchive(filename)
		return derp.Wrap(err, location, "Writing ZIP archive", filename)
	}

	log.Trace().Str("location", location).Str("filename", filename).Msg("ZIP file written to export cache successfully.")
	return nil
}

// Read retrieves a ZIP archive from the export cache.  If the file does not
// exist, then it returns an error
func (service *StreamArchive) Read(streamID primitive.ObjectID, token string, writer io.Writer) error {

	const location = "service.StreamArchive.Read"

	// Find the file in the export cache
	filename := service.filename(streamID, token)
	log.Trace().Str("location", location).Str("filename", filename).Msg("Reading ZIP archive...")

	file, err := service.exportCache.Open(filename)

	if err != nil {
		return derp.Wrap(err, location, "Opening file", filename)
	}

	defer derp.ReportFunc(file.Close)

	// Copy the file to the destination
	if _, err = io.Copy(writer, file); err != nil {
		return derp.Wrap(err, location, "Copying file", filename)
	}

	// Great success
	return nil
}

// Delete removes a ZIP archive from the export cache.
func (service *StreamArchive) Delete(streamID primitive.ObjectID, token string) error {

	const location = "service.StreamArchive.Delete"

	filename := service.filename(streamID, token)
	log.Trace().Str("location", location).Str("filename", filename).Msg("Deleting ZIP archive...")

	// WriteLock for write operations - there can be only one.
	streamArchiveLock.Lock()
	defer streamArchiveLock.Unlock()

	// If the file doesn't already exist, then there is nothing to do.
	if exists, _ := afero.Exists(service.exportCache, filename); !exists {
		return nil
	}

	// Remove the file from the exportCache
	if err := service.exportCache.Remove(filename); err != nil {
		return derp.Wrap(err, location, "Deleting file", filename)
	}

	// Great success
	return nil
}

/******************************************
 * Helper Methods
 ******************************************/

// writeArchive writes a Stream's ZIP archive into file, then closes file, which a remote (S3) cache uploads.
func (service *StreamArchive) writeArchive(session data.Session, file afero.File, stream *model.Stream, options StreamArchiveOptions) error {

	const location = "service.StreamArchive.writeArchive"

	zipWriter := zip.NewWriter(file)

	// Write every entry, and close the partial file if that fails
	if err := service.writeToZip(session, zipWriter, nil, stream, "", options); err != nil {
		service.closeArchive(file)
		return derp.Wrap(err, location, "Writing ZIP entries")
	}

	// Write the ZIP's central directory
	if err := zipWriter.Close(); err != nil {
		service.closeArchive(file)
		return derp.Wrap(err, location, "Closing ZIP writer")
	}

	// RULE: A failed Close is a failed write, because a remote (S3) cache uploads the file here
	if err := file.Close(); err != nil {
		return derp.Wrap(err, location, "Closing ZIP file")
	}

	return nil
}

// closeArchive closes a partial archive that is about to be removed, and reports a failure.
func (service *StreamArchive) closeArchive(file afero.File) {

	const location = "service.StreamArchive.closeArchive"

	if err := file.Close(); err != nil {
		derp.Report(derp.Wrap(err, location, "Closing partial ZIP file", file.Name()))
	}
}

// removeArchive deletes a failed archive, and reports any failure except a file that is already gone.
func (service *StreamArchive) removeArchive(filename string) {

	const location = "service.StreamArchive.removeArchive"

	if err := service.exportCache.Remove(filename); err != nil {

		// The cleanup wants the file gone, and it is
		if errors.Is(err, fs.ErrNotExist) {
			return
		}

		derp.Report(derp.Wrap(err, location, "Removing failed ZIP file", filename))
	}
}

// Some info on FFmpeg metadata
// https://gist.github.com/eyecatchup/0757b3d8b989fe433979db2ea7d95a01
// https://jmesb.com/how_to/create_id3_tags_using_ffmpeg
// https://wiki.multimedia.cx/index.php?title=FFmpeg_Metadata

// How to include album art...
// https://www.bannerbear.com/blog/how-to-add-a-cover-art-to-audio-files-using-ffmpeg/

// writeToZip exports a stream (and potentially its descendents) into a ZIP archive.
// The options say how many levels to traverse, and how to map attachment metadata.
func (service *StreamArchive) writeToZip(session data.Session, zipWriter *zip.Writer, parent *model.Stream, stream *model.Stream, prefix string, options StreamArchiveOptions) error {

	const location = "service.StreamArchive.writeToZip"

	// Determine the filename of the root item
	filename := list.ByDot(prefix)

	if (prefix == "") || (strings.HasSuffix(prefix, "/")) {
		// if this is the top file in a directory, then name it "info"
		// otherwise, we'll just add ".json" to the filename we've been given (below)
		filename = filename.PushTail("info")
	}

	if options.JSON {
		streamData := service.streamService.JSONLD(session, stream)

		// EXPORT A JSON FILE
		filenameJSON := filename.PushTail("json")

		// Create a file in the ZIP archive
		fileWriter, err := zipWriter.Create(filenameJSON.String())

		if err != nil {
			return derp.Wrap(err, location, "Creating JSON-LD file")
		}

		// Marshal the Stream data into JSON
		streamJSON, err := json.MarshalIndent(streamData, "", "\t")

		if err != nil {
			return derp.Wrap(err, location, "Marshalling JSON-LD")
		}

		// Write the JSON-LD to the file
		if _, err := fileWriter.Write(streamJSON); err != nil {
			return derp.Wrap(err, location, "Writing JSON-LD file")
		}
	}

	// Export attachments, if requested
	if options.Attachments {

		// Get all attachments for this Stream
		attachments, err := service.attachmentService.QueryByObjectID(session, model.AttachmentObjectTypeStream, stream.StreamID)

		if err != nil {
			return derp.Wrap(err, location, "Listing attachments")
		}

		c := counter.NewCounter()

		// Count all attachments by category
		for _, attachment := range attachments {
			c.Add(attachment.Category)
		}

		// Add each attachment to the ZIP file
		for _, attachment := range attachments {

			// The filename is the prefix and the category
			filename := list.ByDot(prefix)

			if attachment.Category != "" {
				filename = filename.PushTail(attachment.Category)
			}

			// If there are multiple attachments in the same category, add the counter to the filename
			if count := c.Get(attachment.Category); count > 1 {
				filename = filename.PushTail(fmt.Sprintf("%02d", count))
			}

			if attachment.Label != "" {
				filename = filename.PushTail(attachment.Label)
			}

			// Add the corresponding extension to the filename
			filespec := attachment.FileSpec(nil)
			filename = filename.PushTail(strings.TrimPrefix(filespec.Extension, "."))

			// Map attachment metadata
			if pipeline := options.Pipeline(); pipeline.NotEmpty() {

				// Don't use cache when we're adding custom metadata to files
				filespec.Cache = false

				inSchema := schema.New(schema.Object{
					Properties: schema.ElementMap{
						"parent": model.StreamSchema(),
						"stream": model.StreamSchema(),
					},
				})
				inObject := mapof.Any{
					"parent": parent,
					"stream": stream,
				}

				outSchema := schema.New(schema.Object{
					Wildcard: schema.String{},
				})

				if err := pipeline.Execute(inSchema, inObject, outSchema, &filespec.Metadata); err != nil {
					derp.Report(derp.Wrap(err, location, "Processing metadata"))
					continue
				}
			}

			// Create a fileWriter in the ZIP archive
			fileHeader := zip.FileHeader{
				Name:   filename.String(),
				Method: zip.Store,
			}

			fileWriter, err := zipWriter.CreateHeader(&fileHeader)

			if err != nil {
				return derp.Wrap(err, location, "Creating attachment file")
			}

			// Send the output from the MediaServer through FFmpeg one more time
			// to add metadata to the file *before* it's written to the ZIP archive
			if err := service.mediaserver.Process(context.Background(), filespec, fileWriter); err != nil {
				return derp.Wrap(err, location, "Processing attachment", filespec)
			}
		}
	}

	// Export children, if requested
	if options.HasNext() {
		children, err := service.streamService.RangeByParent(session, stream.StreamID)

		if err != nil {
			return derp.Wrap(err, location, "Listing children")
		}

		index := 1
		nextOptions := options.Next()

		for child := range children {

			prefix := fmt.Sprintf("%02d.%s", index, child.Label)

			if options.Depth > 1 {
				prefix = prefix + "/" // For deeper nesting, create a new directory
			}

			if err := service.writeToZip(session, zipWriter, stream, &child, prefix, nextOptions); err != nil {
				return derp.Wrap(err, location, "Exporting child")
			}

			index = index + 1
		}
	}

	// Success??
	return nil
}

// filename returns the name of the ZIP file that holds a Stream's archive
func (service *StreamArchive) filename(streamID primitive.ObjectID, token string) string {
	return streamID.Hex() + "_" + token + ".zip"
}
