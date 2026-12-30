package handler

import (
	"mime"
	"net/http"
	"strings"

	"github.com/EmissarySocial/emissary/build"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/mediaserver"
	"github.com/benpate/rosetta/list"
	"github.com/benpate/steranko"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// GetDomainAttachment serves a file attached to the Domain record
func GetDomainAttachment(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.GetDomainAttachment"

	// Check ETags to see if the browser already has a copy of this
	if matchHeader := ctx.Request().Header.Get("If-None-Match"); matchHeader == "IMMUTABLE" {
		return ctx.NoContent(http.StatusNotModified)
	}

	readOnlyDomain := factory.Domain().Cached()

	// Load the attachment in order to verify that it is valid for this stream
	attachmentService := factory.Attachment()
	attachmentIDString, err := attachmentToken(ctx, location)

	if err != nil {
		return err
	}

	attachmentID, err := primitive.ObjectIDFromHex(attachmentIDString)

	if err != nil {
		return derp.Wrap(err, location, "Invalid attachmentID", attachmentIDString, derp.WithNotFound())
	}

	attachment := model.NewAttachment(model.AttachmentObjectTypeDomain, readOnlyDomain.DomainID)
	if err := attachmentService.LoadByID(session, model.AttachmentObjectTypeDomain, readOnlyDomain.DomainID, attachmentID, &attachment); err != nil {
		return derp.Wrap(err, location, "Loading attachment")
	}

	// Retrieve the file from the mediaserver
	ms := factory.MediaServer()
	filespec := attachment.FileSpec(ctx.Request().URL)

	setAttachmentHeaders(ctx, attachment, filespec)

	header := ctx.Response().Header()
	header.Set("ETag", "IMMUTABLE")
	header.Set("Cache-Control", "public, max-age=86400") // Store in public caches for 1 day

	if err := ms.Serve(ctx.Response().Writer, ctx.Request(), filespec); err != nil {
		return serveAttachmentError(err, location, attachment)
	}

	return nil
}

// GetSearchTagAttachment serves a file attached to a SearchTag
func GetSearchTagAttachment(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.GetSearchTagAttachment"

	// Check ETags to see if the browser already has a copy of this
	if matchHeader := ctx.Request().Header.Get("If-None-Match"); matchHeader == "IMMUTABLE" {
		return ctx.NoContent(http.StatusNotModified)
	}

	// Locate the SearchTagID
	searchTagID, err := primitive.ObjectIDFromHex(ctx.Param("searchTagId"))

	if err != nil {
		return derp.Wrap(err, location, "Invalid SearchTagID", derp.WithNotFound())
	}

	// Locate the AttachmentID
	attachmentID, err := primitive.ObjectIDFromHex(ctx.Param("attachmentId"))

	if err != nil {
		return derp.Wrap(err, location, "Invalid AttachmentID", derp.WithNotFound())
	}

	// Load the Attachment record from the database
	attachmentService := factory.Attachment()
	attachment := model.NewAttachment(model.AttachmentObjectTypeSearchTag, searchTagID)

	if err := attachmentService.LoadByID(session, model.AttachmentObjectTypeSearchTag, searchTagID, attachmentID, &attachment); err != nil {
		return derp.Wrap(err, location, "Loading attachment")
	}

	// Retrieve the file from the mediaserver
	ms := factory.MediaServer()
	filespec := attachment.FileSpec(ctx.Request().URL)

	setAttachmentHeaders(ctx, attachment, filespec)

	if err := ms.Serve(ctx.Response().Writer, ctx.Request(), filespec); err != nil {
		return serveAttachmentError(err, location, attachment)
	}

	return nil
}

// GetStreamAttachment serves a file attached to a Stream
func GetStreamAttachment(ctx *steranko.Context, factory *service.Factory, session data.Session, stream *model.Stream) error {

	const location = "handler.GetStreamAttachment"

	// Check ETags to see if the browser already has a copy of this
	if matchHeader := ctx.Request().Header.Get("If-None-Match"); matchHeader == "IMMUTABLE" {
		return ctx.NoContent(http.StatusNotModified)
	}

	// Try to find the action requested by the user.  This also enforces user permissions...
	builder, err := build.NewStreamWithoutTemplate(factory, session, ctx.Request(), ctx.Response(), stream, "view")

	if err != nil {
		return derp.Wrap(err, location, "Cannot create builder", stream.StreamID.Hex())
	}

	// Load the attachment in order to verify that it is valid for this stream
	attachmentService := factory.Attachment()
	token, err := attachmentToken(ctx, location)

	if err != nil {
		return err
	}

	attachment := model.NewEmptyAttachment()
	if err := attachmentService.LoadByToken(session, model.AttachmentObjectTypeStream, stream.StreamID, token, &attachment); err != nil {
		return derp.Wrap(err, location, "Loading attachment")
	}

	// RULE: A file sold through the Stream needs more than permission to view the Stream (BUG-006229)
	if !builder.CanViewAttachment(attachment) {

		if builder.IsAuthenticatedOrIdentity() {
			return derp.Forbidden(location, "This file is available only to people who have purchased it", attachment.AttachmentID.Hex())
		}

		return derp.Unauthorized(location, "Sign in to download this file", attachment.AttachmentID.Hex())
	}

	// RULE: A file that is not stored yet is never handed to the MediaServer, which would cache
	// an empty result for it.  A page links to an imported file before the file arrives.
	if !attachment.IsStored() {
		return serveUnstoredAttachment(ctx, attachment)
	}

	// Retrieve the file from the mediaserver
	ms := factory.MediaServer()
	filespec := attachment.FileSpec(ctx.Request().URL)

	setAttachmentHeaders(ctx, attachment, filespec)

	// RULE: A shared cache answers without asking, so it may hold only what everyone may read
	if !stream.DefaultAllowAnonymous() || builder.IsPrivilegedAttachment(attachment) {
		header := ctx.Response().Header()
		header.Set("Cache-Control", "private") // Store only in private caches for 1 day
	}

	if err := ms.Serve(ctx.Response().Writer, ctx.Request(), filespec); err != nil {
		return serveAttachmentError(err, location, attachment)
	}

	return nil
}

// GetUserAttachment serves a file attached to a User profile
func GetUserAttachment(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

	const location = "handler.GetUserAttachment"

	// Check ETags to see if the browser already has a copy of this
	if matchHeader := ctx.Request().Header.Get("If-None-Match"); matchHeader == "IMMUTABLE" {
		return ctx.NoContent(http.StatusNotModified)
	}

	// IF the website visitor cannot see this User, then they cannot see this User's attachments.
	if !isUserVisible(ctx, user) {
		return derp.Forbidden(location, "Cannot view attachments for an unpublished user")
	}

	// Load the attachment from the database
	attachmentService := factory.Attachment()
	token, err := attachmentToken(ctx, location)

	if err != nil {
		return err
	}

	attachment := model.NewEmptyAttachment()

	if err := attachmentService.LoadByToken(session, model.AttachmentObjectTypeUser, user.UserID, token, &attachment); err != nil {
		return derp.Wrap(err, location, "Loading attachment")
	}

	// Retrieve the file from the mediaserver
	ms := factory.MediaServer()
	filespec := attachment.FileSpec(ctx.Request().URL)

	setAttachmentHeaders(ctx, attachment, filespec)

	if err := ms.Serve(ctx.Response().Writer, ctx.Request(), filespec); err != nil {
		return serveAttachmentError(err, location, attachment)
	}

	// Successfully delivered the Attachments
	return nil
}

// attachmentToken returns the token before the first dot of the route's attachmentId parameter.
// It refuses a parameter that contains a slash or a percent-escape.
func attachmentToken(ctx *steranko.Context, location string) (string, error) {

	param := ctx.Param("attachmentId")

	// RULE: Echo routes on the raw path, so "%2F" stays inside the parameter
	// while the decoded URL.Path splits there into a second filename.
	if strings.ContainsAny(param, "/%") {
		return "", derp.NotFound(location, "Invalid attachmentId")
	}

	return list.Dot(param).First(), nil
}

// setAttachmentHeaders writes the headers that tell a browser how to treat an Attachment.
func setAttachmentHeaders(ctx *steranko.Context, attachment model.Attachment, filespec mediaserver.FileSpec) {

	// Attachments are the one place where a visitor's browser reads bytes that another
	// User chose, so the response has to describe them narrowly enough that they cannot
	// act.  `filespec` must be the same one handed to MediaServer.Serve, or these headers
	// describe a file that is not the one being sent.

	header := ctx.Response().Header()

	// Never let a browser look past the Content-Type below and guess for itself.
	header.Set("X-Content-Type-Options", "nosniff")

	// Attachments are passive data.  They never need script, subresources, or an origin.
	// This replaces the default CSP, so it repeats the default frame policy (BUG-002968).
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'self'")

	// MediaServer re-encodes this file, so the body is freshly generated media and
	// `filespec` names the allow-listed format it will be generated in.
	if attachment.CanServeInline() {

		if contentType := filespec.MimeType(); contentType != "" {
			header.Set("Content-Type", contentType)
			return
		}
	}

	// RULE: Every other file reaches the client byte-for-byte, so it is typed as opaque
	// data and pushed into a download.  Left alone, http.ServeContent would type it from
	// the *request* URL's extension (or by sniffing it), and an uploaded HTML file would
	// run as a document on this domain.
	header.Set("Content-Type", "application/octet-stream")
	header.Set("Content-Disposition", attachmentContentDisposition(attachment.Original))
}

// attachmentContentDisposition builds a Content-Disposition header that forces a download.
func attachmentContentDisposition(filename string) string {

	filename = strings.TrimSpace(filename)

	if filename == "" {
		return "attachment"
	}

	// The filename was chosen by whoever uploaded the file, so it goes through
	// mime.FormatMediaType, which quotes and percent-encodes it (including any CRLF
	// that would otherwise forge a header).  An unencodable name comes back empty.
	result := mime.FormatMediaType("attachment", map[string]string{"filename": filename})

	if result == "" {
		return "attachment"
	}

	return result
}

// serveAttachmentError translates a mediaserver.Serve failure into an HTTP response.
// A file that cannot be processed (for instance an attachment whose stored bytes are
// not a decodable image) would otherwise surface as an HTTP 500 on every request.
// We downgrade it to a 404 so a single broken attachment does not read as a server
// fault -- the browser simply renders its normal broken-image state instead.
func serveAttachmentError(err error, location string, attachment model.Attachment) error {
	return derp.Wrap(err, location, "Serving attachment file", attachment.AttachmentID.Hex(), derp.WithNotFound())
}

// attachmentRetryAfter is how many seconds a client is asked to wait for a file still being copied
// in.  A download waits for the queue's storage poller, which checks once a minute when idle.
const attachmentRetryAfter = "30"

// serveUnstoredAttachment answers for an attachment whose file is not in the MediaServer: 503 while
// it is being copied in, and 404 once it has failed.  It writes the response itself rather than
// returning an error, because every request for a page's images would otherwise be filed in the
// error log.
func serveUnstoredAttachment(ctx *steranko.Context, attachment model.Attachment) error {

	// RULE: Nothing may keep this answer.  The file may arrive in seconds, or on the next sync,
	// and a cached miss would outlive it.
	ctx.Response().Header().Set("Cache-Control", "no-store")

	if attachment.Status == model.AttachmentStatusWorking {
		ctx.Response().Header().Set("Retry-After", attachmentRetryAfter)
		return ctx.NoContent(http.StatusServiceUnavailable)
	}

	return ctx.NoContent(http.StatusNotFound)
}
