package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/mediaserver"
	"github.com/benpate/rosetta/list"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestAttachmentToken confirms that the attachment routes refuse a parameter that names a second
// file after an encoded slash, and accept the URLs that pages link to (BUG-308).
func TestAttachmentToken(t *testing.T) {

	id := primitive.NewObjectID().Hex()
	other := primitive.NewObjectID().Hex()

	var token string
	var tokenErr error

	read := func(c echo.Context) error {
		token, tokenErr = attachmentToken(&steranko.Context{Context: c}, "TestAttachmentToken")
		return nil
	}

	router := echo.New()
	router.GET("/.domain/attachments/:attachmentId", read)
	router.GET("/:stream/attachments/:attachmentId", read)
	router.GET("/@:userId/attachments/:attachmentId", read)

	for _, prefix := range []string{"/.domain", "/some-stream", "/@" + primitive.NewObjectID().Hex()} {

		table := []struct {
			parameter string
			expected  string
		}{
			{id, id},
			{id + ".webp", id},
			{id + ".webp?width=300", id},
			{id + ".x%2F" + other + ".pdf", ""},
			{id + ".x%2f" + other + ".pdf", ""},
			{id + "%2F" + other, ""},
			{id + ".x%252F" + other + ".pdf", ""},
		}

		for _, row := range table {

			token, tokenErr = "", nil
			router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, prefix+"/attachments/"+row.parameter, nil))

			if row.expected == "" {
				require.Error(t, tokenErr, "prefix=%q parameter=%q", prefix, row.parameter)
				require.True(t, derp.IsNotFound(tokenErr), "a refused parameter reads as a missing file")
				continue
			}

			require.NoError(t, tokenErr, "prefix=%q parameter=%q", prefix, row.parameter)
			require.Equal(t, row.expected, token, "prefix=%q parameter=%q", prefix, row.parameter)
		}
	}
}

// TestAttachmentRoutes_EncodedSlashServesTheAuthorizedFile confirms that a request naming a
// second attachment after an encoded slash is served the attachment it authorized (BUG-308).
// It reads the parameter without attachmentToken, so it tests the FileSpec on its own.
func TestAttachmentRoutes_EncodedSlashServesTheAuthorizedFile(t *testing.T) {

	authorizedID := primitive.NewObjectID()
	otherID := primitive.NewObjectID()

	originals := afero.NewMemMapFs()
	require.NoError(t, afero.WriteFile(originals, authorizedID.Hex(), []byte("the authorized file"), 0600))
	require.NoError(t, afero.WriteFile(originals, otherID.Hex(), []byte("somebody else's file"), 0600))

	working := mediaserver.NewWorkingDirectory(t.TempDir(), time.Minute, 10)
	t.Cleanup(working.Close)

	ms := mediaserver.New(originals, afero.NewMemMapFs(), working)

	// Each route reads the request the way its handler does: the token before the first dot
	// of the route parameter picks the record, and the record builds the FileSpec.
	serve := func(c echo.Context) error {
		ctx := &steranko.Context{Context: c}

		attachmentID, err := primitive.ObjectIDFromHex(list.Dot(ctx.Param("attachmentId")).First())
		require.NoError(t, err)
		require.Equal(t, authorizedID, attachmentID, "the route authorizes the first attachment")

		attachment := model.NewAttachment(model.AttachmentObjectTypeDomain, primitive.NewObjectID())
		attachment.AttachmentID = attachmentID
		attachment.Original = "report.pdf"

		filespec := attachment.FileSpec(ctx.Request().URL)
		setAttachmentHeaders(ctx, attachment, filespec)

		return ms.Serve(ctx.Response().Writer, ctx.Request(), filespec)
	}

	router := echo.New()
	router.GET("/.domain/attachments/:attachmentId", serve)
	router.GET("/:stream/attachments/:attachmentId", serve)
	router.GET("/@:userId/attachments/:attachmentId", serve)

	for _, prefix := range []string{"/.domain", "/some-stream", "/@" + primitive.NewObjectID().Hex()} {
		t.Run(prefix, func(t *testing.T) {

			target := prefix + "/attachments/" + authorizedID.Hex() + ".x%2F" + otherID.Hex() + ".pdf"
			recorder := httptest.NewRecorder()

			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))

			require.Equal(t, http.StatusOK, recorder.Code)
			require.Equal(t, "the authorized file", recorder.Body.String())
		})
	}
}
