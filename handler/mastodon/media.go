package mastodon

import (
	"bytes"
	"image"
	_ "image/gif"  // registers GIF with image.DecodeConfig
	_ "image/jpeg" // registers JPEG with image.DecodeConfig
	_ "image/png"  // registers PNG with image.DecodeConfig
	"io"
	"net/http"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// mediaCategory is the Attachment Category a Mastodon-API upload is filed under, so it can be
// told apart from attachments the web app's own upload steps create (icons, editorjs images).
const mediaCategory = "mastodon-media"

// https://docs.joinmastodon.org/methods/media/
//
// RULE: media uploads before the status exists, so this has no Stream yet -- it's filed
// under the caller's User until PostStatus re-parents it (see setStatusMedia).
func PostMedia(serverFactory *server.Factory) func(model.Authorization, txn.PostMedia) (object.MediaAttachment, error) {

	const location = "handler.mastodon.PostMedia"

	return func(auth model.Authorization, t txn.PostMedia) (object.MediaAttachment, error) {

		if t.File == nil {
			return object.MediaAttachment{}, derp.BadRequest(location, "No file was uploaded")
		}

		factory, session, cancel, err := statusSession(serverFactory, t.Host, location)

		if err != nil {
			return object.MediaAttachment{}, err
		}

		defer cancel()

		source, err := t.File.Open()

		if err != nil {
			return object.MediaAttachment{}, derp.Wrap(err, location, "Opening uploaded file")
		}

		// Closing a read-only upload has nothing to flush, so its error changes nothing
		defer func() {
			_ = source.Close()
		}()

		reader, contentType, width, height, err := sniffMedia(source)

		if err != nil {
			return object.MediaAttachment{}, derp.Wrap(err, location, "Reading uploaded file")
		}

		attachment := model.NewAttachment(model.AttachmentObjectTypeUser, auth.UserID)
		attachment.Original = t.File.Filename
		attachment.ContentType = contentType
		attachment.Category = mediaCategory
		attachment.Description = t.Description
		attachment.Width = width
		attachment.Height = height

		attachmentService := factory.Attachment()
		mediaServer := factory.MediaServer()
		filename := attachment.AttachmentID.Hex()

		err = storeMedia(
			func() error { return attachmentService.Schema().Validate(&attachment) },
			func() error { return mediaServer.Put(filename, reader) },
			func() error { return attachmentService.Save(session, &attachment, "Uploaded via Mastodon API") },
			func() error { return mediaServer.Delete(filename) },
		)

		if err != nil {
			return object.MediaAttachment{}, derp.Wrap(err, location, "Storing upload")
		}

		return attachmentToMediaAttachment(attachment), nil
	}
}

// storeMedia validates an upload's record, writes its file, then saves the record,
// removing the file again if the record cannot be saved
func storeMedia(validate func() error, putFile func() error, saveRecord func() error, removeFile func() error) error {

	const location = "handler.mastodon.storeMedia"

	// RULE: Check the record first, so an invalid upload never writes a file
	if err := validate(); err != nil {
		return derp.Wrap(err, location, "Validating attachment")
	}

	// Write the file
	if err := putFile(); err != nil {
		return derp.Wrap(err, location, "Saving uploaded file")
	}

	// RULE: A file with no record is unreachable, so remove it when the record fails
	if err := saveRecord(); err != nil {

		if removeErr := removeFile(); removeErr != nil {
			derp.Report(derp.Wrap(removeErr, location, "Removing orphaned file"))
		}

		return derp.Wrap(err, location, "Saving attachment record")
	}

	// Picture perfect
	return nil
}

// sniffLimit is the most of an upload read while looking for its size. Phone photos keep EXIF
// data and color profiles ahead of the size, in segments of up to 64 KB each.
const sniffLimit = 512 * 1024

// sniffMedia detects a file's real content type and (for images) dimensions from its own bytes,
// never the client-supplied filename. The returned reader replays the full stream afterward.
func sniffMedia(source io.Reader) (io.Reader, string, int, int, error) {

	const location = "handler.mastodon.sniffMedia"

	// Keep every byte read while sniffing, so the caller can replay the whole file afterward
	var sniffed bytes.Buffer
	peek := io.TeeReader(io.LimitReader(source, sniffLimit), &sniffed)

	// Detect the content type from the first 512 bytes
	header := make([]byte, 512)
	headerLength, err := io.ReadFull(peek, header)

	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, "", 0, 0, derp.Wrap(err, location, "Reading file header")
	}

	contentType := http.DetectContentType(header[:headerLength])

	// Read the image's size, which may sit past metadata such as a photo's EXIF data.
	// A size beyond sniffLimit is left at zero, and a non-image simply fails to decode.
	width, height := 0, 0

	if config, _, err := image.DecodeConfig(io.MultiReader(bytes.NewReader(header[:headerLength]), peek)); err == nil {
		width = config.Width
		height = config.Height
	}

	// Replay what was sniffed, then the rest of the file
	return io.MultiReader(&sniffed, source), contentType, width, height, nil
}

// https://docs.joinmastodon.org/methods/media/#get
//
// A client polls this while an upload is still processing; this server always finishes synchronously.
func GetMedia(serverFactory *server.Factory) func(model.Authorization, txn.GetMedia) (object.MediaAttachment, error) {

	const location = "handler.mastodon.GetMedia"

	return func(auth model.Authorization, t txn.GetMedia) (object.MediaAttachment, error) {

		factory, session, cancel, err := statusSession(serverFactory, t.Host, location)

		if err != nil {
			return object.MediaAttachment{}, err
		}

		defer cancel()

		attachment, err := loadCallerMedia(factory, session, auth, t.ID)

		if err != nil {
			return object.MediaAttachment{}, derp.Wrap(err, location, "Loading media", t.ID)
		}

		return attachmentToMediaAttachment(attachment), nil
	}
}

// https://docs.joinmastodon.org/methods/media/#update
//
// Lets the caller change a photo's alt text, whether or not it's attached to a post yet.
func PutMedia(serverFactory *server.Factory) func(model.Authorization, txn.PutMedia) (object.MediaAttachment, error) {

	const location = "handler.mastodon.PutMedia"

	return func(auth model.Authorization, t txn.PutMedia) (object.MediaAttachment, error) {

		factory, session, cancel, err := statusSession(serverFactory, t.Host, location)

		if err != nil {
			return object.MediaAttachment{}, err
		}

		defer cancel()

		attachment, err := loadCallerMedia(factory, session, auth, t.ID)

		if err != nil {
			return object.MediaAttachment{}, derp.Wrap(err, location, "Loading media", t.ID)
		}

		attachment.Description = t.Description

		if err := factory.Attachment().Save(session, &attachment, "Updated via Mastodon API"); err != nil {
			return object.MediaAttachment{}, derp.Wrap(err, location, "Saving attachment")
		}

		return attachmentToMediaAttachment(attachment), nil
	}
}

// loadCallerMedia loads a Mastodon-API media attachment the caller is allowed to see or edit:
// either their own still-pending upload (see PostMedia), or one already attached to a Stream
// they wrote, or any Stream for a domain owner (per userOwnsStream -- editing alt text is a write).
func loadCallerMedia(factory *service.Factory, session data.Session, auth model.Authorization, mediaID string) (model.Attachment, error) {

	const location = "handler.mastodon.loadCallerMedia"

	// RULE: An ID that cannot be a media ID names no media, which is a 404 and not a server failure
	attachmentID, err := primitive.ObjectIDFromHex(mediaID)

	if err != nil {
		return model.Attachment{}, derp.NotFound(location, "Media not found", mediaID)
	}

	// The caller's own pending upload
	attachment := model.NewEmptyAttachment()

	if err := factory.Attachment().LoadByID(session, model.AttachmentObjectTypeUser, auth.UserID, attachmentID, &attachment); err == nil {
		if attachment.Category == mediaCategory {
			return attachment, nil
		}
	} else if !derp.IsNotFound(err) {
		return model.Attachment{}, derp.Wrap(err, location, "Loading pending media", mediaID)
	}

	// Otherwise, media already attached to a Stream
	if err := factory.Attachment().Load(session, exp.Equal("_id", attachmentID).AndEqual("objectType", model.AttachmentObjectTypeStream), &attachment); err != nil {
		return model.Attachment{}, mediaLookupError(err, location, mediaID)
	}

	stream := model.NewStream()

	if err := factory.Stream().LoadByID(session, attachment.ObjectID, &stream); err != nil {
		return model.Attachment{}, mediaLookupError(err, location, mediaID)
	}

	if err := userOwnsStream(&auth, &stream); err != nil {
		return model.Attachment{}, derp.Forbidden(location, "Media does not belong to this account", mediaID)
	}

	return attachment, nil
}

// mediaLookupError answers 404 for media that is not there, and returns any other failure as itself
func mediaLookupError(err error, location string, mediaID string) error {

	if derp.IsNotFound(err) {
		return derp.NotFound(location, "Media not found", mediaID)
	}

	return derp.Wrap(err, location, "Loading media", mediaID)
}

// setStatusMedia makes a Stream's media exactly the requested attachments, in order: it attaches
// the caller's unattached uploads, ranks every attachment by position, and unattaches the rest.
func setStatusMedia(factory *service.Factory, session data.Session, auth model.Authorization, stream *model.Stream, mediaIDs []string) error {

	const location = "handler.mastodon.setStatusMedia"

	attachmentService := factory.Attachment()

	// Load the media on the Stream now
	current, err := attachmentService.QueryByObjectID(session, model.AttachmentObjectTypeStream, stream.StreamID)

	if err != nil {
		return derp.Wrap(err, location, "Loading current media", stream.StreamID)
	}

	// Work out the whole change before writing any of it
	loadUnattached := func(attachmentID primitive.ObjectID) (model.Attachment, error) {
		attachment := model.NewEmptyAttachment()
		err := attachmentService.LoadByID(session, model.AttachmentObjectTypeUser, auth.UserID, attachmentID, &attachment)
		return attachment, err
	}

	keep, remove, err := planStatusMedia(current, mediaIDs, loadUnattached)

	if err != nil {
		return derp.Wrap(err, location, "Planning media", stream.StreamID)
	}

	// Attach and rank the media the status keeps, saving only what changed
	for index := range keep {

		attachment := &keep[index]
		rank := index + 1

		if attachment.ObjectType == model.AttachmentObjectTypeStream && attachment.ObjectID == stream.StreamID && attachment.Rank == rank {
			continue
		}

		attachment.ObjectType = model.AttachmentObjectTypeStream
		attachment.ObjectID = stream.StreamID
		attachment.Rank = rank

		if err := attachmentService.Save(session, attachment, "Attached to status via Mastodon API"); err != nil {
			return derp.Wrap(err, location, "Attaching media to status", attachment.AttachmentID)
		}
	}

	// Removed media goes back to its author's unattached uploads, as Mastodon keeps it,
	// so a client can attach it again.  Nothing is deleted.
	ownerID := stream.AttributedTo.UserID

	if ownerID.IsZero() {
		ownerID = auth.UserID
	}

	for index := range remove {

		attachment := &remove[index]
		attachment.ObjectType = model.AttachmentObjectTypeUser
		attachment.ObjectID = ownerID
		attachment.Rank = 0

		if err := attachmentService.Save(session, attachment, "Removed from status via Mastodon API"); err != nil {
			return derp.Wrap(err, location, "Removing media from status", attachment.AttachmentID)
		}
	}

	// Picture perfect.
	return nil
}

// planStatusMedia returns the attachments a Stream keeps, in the requested order, and the ones it
// loses, given its current media and the caller's requested media IDs.  It writes nothing.
func planStatusMedia(current []model.Attachment, mediaIDs []string, loadUnattached func(primitive.ObjectID) (model.Attachment, error)) ([]model.Attachment, []model.Attachment, error) {

	const location = "handler.mastodon.planStatusMedia"

	// RULE: A status carries at most the number of attachments the instance advertises
	if len(mediaIDs) > instanceMaxMediaAttachments {
		return nil, nil, derp.BadRequest(location, "Too many media attachments", len(mediaIDs), derp.WithCode(http.StatusUnprocessableEntity))
	}

	onStream := make(map[primitive.ObjectID]model.Attachment, len(current))

	for _, attachment := range current {
		onStream[attachment.AttachmentID] = attachment
	}

	// Resolve each requested ID, either to media already on the Stream or to an unattached upload
	keep := make([]model.Attachment, 0, len(mediaIDs))
	kept := make(map[primitive.ObjectID]struct{}, len(mediaIDs))

	for _, mediaID := range mediaIDs {

		attachmentID, err := primitive.ObjectIDFromHex(mediaID)

		if err != nil {
			return nil, nil, derp.BadRequest(location, "Invalid media ID", mediaID, derp.WithCode(http.StatusUnprocessableEntity))
		}

		// A repeated ID is attached once, at its first position
		if _, isKept := kept[attachmentID]; isKept {
			continue
		}

		attachment, isOnStream := onStream[attachmentID]

		if !isOnStream {

			unattached, err := loadUnattached(attachmentID)

			// RULE: Only the caller's own unattached Mastodon uploads can be added to a status
			if err != nil || unattached.Category != mediaCategory {
				return nil, nil, derp.BadRequest(location, "Media not found, or already attached to another post", mediaID, derp.WithCode(http.StatusUnprocessableEntity))
			}

			attachment = unattached
		}

		kept[attachmentID] = struct{}{}
		keep = append(keep, attachment)
	}

	// Everything else on the Stream comes off
	remove := make([]model.Attachment, 0, len(current))

	for _, attachment := range current {

		if _, isKept := kept[attachment.AttachmentID]; isKept {
			continue
		}

		// RULE: Only Mastodon uploads can be removed here; media the website added is managed there
		if attachment.Category != mediaCategory {
			return nil, nil, derp.BadRequest(location, "This media can only be removed on the website", attachment.AttachmentID.Hex(), derp.WithCode(http.StatusUnprocessableEntity))
		}

		remove = append(remove, attachment)
	}

	return keep, remove, nil
}

// attachmentToMediaAttachment converts a saved Attachment into its Mastodon API equivalent.
func attachmentToMediaAttachment(attachment model.Attachment) object.MediaAttachment {

	mediaType := mediaAttachmentType(attachment.ContentType)

	previewURL := ""

	if mediaType == "image" {
		previewURL = attachment.URL
	}

	meta := map[string]any{}

	if attachment.Width > 0 && attachment.Height > 0 {
		meta["original"] = map[string]any{
			"width":  attachment.Width,
			"height": attachment.Height,
		}
	}

	return object.MediaAttachment{
		ID:          attachment.AttachmentID.Hex(),
		Type:        mediaType,
		URL:         attachment.URL,
		PreviewURL:  previewURL,
		Description: attachment.Description,
		Meta:        meta,
	}
}

// mediaAttachmentType derives the Mastodon media type [image|video|audio] from a real MIME type.
// Anything else falls back to "image" -- Mastodon defines no "unknown" category.
func mediaAttachmentType(contentType string) string {

	switch {

	case len(contentType) >= 6 && contentType[:6] == "video/":
		return "video"

	case len(contentType) >= 6 && contentType[:6] == "audio/":
		return "audio"

	default:
		return "image"
	}
}
