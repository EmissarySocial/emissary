package mastodon

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// testPNG returns a real, valid PNG of the given size, so sniffMedia has genuine image bytes
// to detect -- not a hand-rolled header that happens to pass a magic-number check.
func testPNG(t *testing.T, width int, height int) []byte {

	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.White)

	var buffer bytes.Buffer
	require.NoError(t, png.Encode(&buffer, img))

	return buffer.Bytes()
}

func TestSniffMedia_DetectsRealImageDimensions(t *testing.T) {

	data := testPNG(t, 40, 30)

	reader, contentType, width, height, err := sniffMedia(bytes.NewReader(data))

	require.NoError(t, err)
	require.Equal(t, "image/png", contentType)
	require.Equal(t, 40, width)
	require.Equal(t, 30, height)

	// The full file must still be readable afterward -- sniffing peeks, it must not consume.
	replayed, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, data, replayed)
}

func TestSniffMedia_NonImageHasNoDimensionsButStillReplays(t *testing.T) {

	data := []byte("just some plain text, not an image at all")

	reader, contentType, width, height, err := sniffMedia(bytes.NewReader(data))

	require.NoError(t, err)
	require.Contains(t, contentType, "text/plain")
	require.Equal(t, 0, width)
	require.Equal(t, 0, height)

	replayed, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, data, replayed)
}

func TestSniffMedia_FileShorterThanThePeekWindow(t *testing.T) {

	data := []byte("tiny")

	reader, _, width, height, err := sniffMedia(bytes.NewReader(data))

	require.NoError(t, err)
	require.Equal(t, 0, width)
	require.Equal(t, 0, height)

	replayed, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, data, replayed)
}

// testCameraJPEG returns a real JPEG of the given size with metadata segments of the given sizes
// in front of its frame header, the way phone cameras store EXIF and color profiles.
func testCameraJPEG(t *testing.T, width int, height int, segmentSizes ...int) []byte {

	t.Helper()

	// Encode a plain JPEG
	var encoded bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	require.NoError(t, jpeg.Encode(&encoded, img, nil))

	// Put an APP1 (EXIF) segment of each size right after the start-of-image marker
	var result bytes.Buffer
	result.Write(encoded.Bytes()[:2])

	for _, size := range segmentSizes {
		segment := append([]byte("Exif\x00\x00"), make([]byte, size-6)...)
		length := len(segment) + 2
		result.Write([]byte{0xFF, 0xE1, byte(length >> 8), byte(length)})
		result.Write(segment)
	}

	result.Write(encoded.Bytes()[2:])
	return result.Bytes()
}

// TestSniffMedia_CameraJPEG checks that metadata ahead of a JPEG's frame header does not hide its size
func TestSniffMedia_CameraJPEG(t *testing.T) {

	data := testCameraJPEG(t, 40, 30, 12_000, 536)

	reader, contentType, width, height, err := sniffMedia(bytes.NewReader(data))

	require.NoError(t, err)
	require.Equal(t, "image/jpeg", contentType)
	require.Equal(t, 40, width)
	require.Equal(t, 30, height)

	// Everything read while finding the size must still reach the caller
	replayed, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, data, replayed)
}

// TestSniffMedia_MetadataPastTheLimit checks that a file whose size sits beyond the read limit
// is still saved whole, just without a size
func TestSniffMedia_MetadataPastTheLimit(t *testing.T) {

	// Fill more than sniffLimit with 60 KB metadata segments
	segments := make([]int, sniffLimit/60_000+1)

	for index := range segments {
		segments[index] = 60_000
	}

	data := testCameraJPEG(t, 40, 30, segments...)

	reader, contentType, width, height, err := sniffMedia(bytes.NewReader(data))

	require.NoError(t, err)
	require.Equal(t, "image/jpeg", contentType)
	require.Equal(t, 0, width)
	require.Equal(t, 0, height)

	replayed, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, data, replayed)
}

func TestMediaAttachmentType(t *testing.T) {

	require.Equal(t, "image", mediaAttachmentType("image/png"))
	require.Equal(t, "video", mediaAttachmentType("video/mp4"))
	require.Equal(t, "audio", mediaAttachmentType("audio/mpeg"))

	// Mastodon defines no "file"/"unknown" status-media type, so an unrecognized upload
	// (a PDF, an octet-stream) falls back to "image" rather than an empty/invalid type.
	require.Equal(t, "image", mediaAttachmentType("application/pdf"))
	require.Equal(t, "image", mediaAttachmentType(""))
}

func TestAttachmentToMediaAttachment(t *testing.T) {

	sized := model.NewAttachment(model.AttachmentObjectTypeUser, primitive.NewObjectID())
	sized.ContentType = "image/jpeg"
	sized.URL = "https://example.com/photo.jpg"
	sized.Description = "A photo"
	sized.Width = 800
	sized.Height = 600

	result := attachmentToMediaAttachment(sized)

	require.Equal(t, "image", result.Type)
	require.Equal(t, "https://example.com/photo.jpg", result.URL)
	require.Equal(t, "https://example.com/photo.jpg", result.PreviewURL) // images preview as themselves
	require.Equal(t, "A photo", result.Description)
	require.Equal(t, map[string]any{"width": 800, "height": 600}, result.Meta["original"])

	unsized := model.NewAttachment(model.AttachmentObjectTypeUser, sized.ObjectID)
	unsized.ContentType = "video/mp4"
	unsized.URL = "https://example.com/clip.mp4"

	videoResult := attachmentToMediaAttachment(unsized)

	require.Equal(t, "video", videoResult.Type)
	require.Empty(t, videoResult.PreviewURL) // no thumbnail to offer for video
	require.NotContains(t, videoResult.Meta, "original")
}

// m2Upload builds the file part of a multipart upload, as echo would bind it
func m2Upload(t *testing.T, filename string, content []byte) *multipart.FileHeader {

	t.Helper()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	part, err := writer.CreateFormFile("file", filename)
	require.NoError(t, err)

	_, err = part.Write(content)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	request := httptest.NewRequest(http.MethodPost, "/api/v2/media", body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	require.NoError(t, request.ParseMultipartForm(32<<20))

	return request.MultipartForm.File["file"][0]
}

// m2FailingReader is a reader that returns some bytes and then a fixed error
type m2FailingReader struct {
	content []byte
	failure error
}

// Read returns the remaining content, then the failure
func (reader *m2FailingReader) Read(buffer []byte) (int, error) {

	if len(reader.content) == 0 {
		return 0, reader.failure
	}

	count := copy(buffer, reader.content)
	reader.content = reader.content[count:]

	return count, nil
}

// TestSniffMedia_Inputs covers empty files, other image types, files that lie, and a failing reader
func TestSniffMedia_Inputs(t *testing.T) {

	t.Run("an empty file is plain text with no size", func(t *testing.T) {

		reader, contentType, width, height, err := sniffMedia(bytes.NewReader(nil))

		require.NoError(t, err)
		require.Equal(t, "text/plain; charset=utf-8", contentType)
		require.Zero(t, width)
		require.Zero(t, height)

		replayed, err := io.ReadAll(reader)
		require.NoError(t, err)
		require.Empty(t, replayed)
	})

	t.Run("a read error other than the end of the file is returned", func(t *testing.T) {

		failure := errors.New("disk on fire")
		reader, contentType, width, height, err := sniffMedia(&m2FailingReader{content: []byte("abc"), failure: failure})

		require.ErrorIs(t, err, failure)
		require.Equal(t, "Reading file header", derp.Message(err))
		require.Nil(t, reader)
		require.Empty(t, contentType)
		require.Zero(t, width)
		require.Zero(t, height)
	})

	t.Run("a file longer than the peek window replays whole", func(t *testing.T) {

		data := append(testPNG(t, 300, 200), bytes.Repeat([]byte{0xAB}, 5000)...)
		reader, contentType, width, height, err := sniffMedia(bytes.NewReader(data))

		require.NoError(t, err)
		require.Equal(t, "image/png", contentType)
		require.Equal(t, 300, width)
		require.Equal(t, 200, height)

		replayed, err := io.ReadAll(reader)
		require.NoError(t, err)
		require.Equal(t, data, replayed)
	})

	t.Run("a GIF with a small palette reports its size", func(t *testing.T) {

		picture := image.NewPaletted(image.Rect(0, 0, 12, 7), color.Palette{color.Black, color.White})

		var gifBytes bytes.Buffer
		require.NoError(t, gif.Encode(&gifBytes, picture, nil))
		_, contentType, width, height, err := sniffMedia(&gifBytes)
		require.NoError(t, err)
		require.Equal(t, "image/gif", contentType)
		require.Equal(t, []int{12, 7}, []int{width, height})

	})

	t.Run("a JPEG reports its size only when it starts with a JFIF header", func(t *testing.T) {

		var plain bytes.Buffer
		require.NoError(t, jpeg.Encode(&plain, image.NewRGBA(image.Rect(0, 0, 12, 7)), nil))

		// Without a JFIF header the decoder reads on to the scan data, which lies past the 512 bytes
		// that are sniffed. So a JPEG with no JFIF header, as cameras write them, is stored unsized. That looks wrong.
		_, contentType, width, height, err := sniffMedia(bytes.NewReader(plain.Bytes()))
		require.NoError(t, err)
		require.Equal(t, "image/jpeg", contentType)
		require.Equal(t, []int{0, 0}, []int{width, height})

		jfifHeader := []byte{0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00}
		withHeader := slices.Concat(plain.Bytes()[:2], jfifHeader, plain.Bytes()[2:])

		_, contentType, width, height, err = sniffMedia(bytes.NewReader(withHeader))
		require.NoError(t, err)
		require.Equal(t, "image/jpeg", contentType)
		require.Equal(t, []int{12, 7}, []int{width, height})
	})

	t.Run("a GIF with a full palette has a type and no size", func(t *testing.T) {

		// Reading a GIF's size means reading its 768-byte colour table, which does not fit in the
		// 512 bytes that are sniffed. So an ordinary 256-colour GIF is stored unsized. That looks wrong.
		var gifBytes bytes.Buffer
		require.NoError(t, gif.Encode(&gifBytes, image.NewRGBA(image.Rect(0, 0, 12, 7)), nil))

		_, contentType, width, height, err := sniffMedia(&gifBytes)
		require.NoError(t, err)
		require.Equal(t, "image/gif", contentType)
		require.Equal(t, []int{0, 0}, []int{width, height})
	})

	t.Run("a PNG cut off inside its header has a type and no size", func(t *testing.T) {
		_, contentType, width, height, err := sniffMedia(bytes.NewReader(testPNG(t, 40, 30)[:12]))
		require.NoError(t, err)
		require.Equal(t, "image/png", contentType)
		require.Zero(t, width)
		require.Zero(t, height)
	})

	t.Run("a web page is called a web page, whatever its name was", func(t *testing.T) {
		_, contentType, _, _, err := sniffMedia(strings.NewReader("<html><script>alert(1)</script></html>"))
		require.NoError(t, err)
		require.Equal(t, "text/html; charset=utf-8", contentType)
	})

	t.Run("a PNG header that claims a huge size is believed", func(t *testing.T) {

		// The size comes from the header alone and nothing checks it against the pixels that follow
		data := testPNG(t, 1, 1)
		binary.BigEndian.PutUint32(data[16:20], 100000)
		binary.BigEndian.PutUint32(data[20:24], 100000)
		binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))

		_, contentType, width, height, err := sniffMedia(bytes.NewReader(data))
		require.NoError(t, err)
		require.Equal(t, "image/png", contentType)
		require.Equal(t, []int{100000, 100000}, []int{width, height})
	})
}

// TestMediaAttachmentType_Shapes covers content types that only resemble video or audio
func TestMediaAttachmentType_Shapes(t *testing.T) {

	check := func(name string, contentType string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, mediaAttachmentType(contentType))
		})
	}

	check("video with parameters", "video/mp4; codecs=avc1", "video")
	check("only the video prefix", "video/", "video")
	check("only the audio prefix", "audio/", "audio")
	check("the word video with no slash", "video", "image")
	check("five characters", "audio", "image")
	check("capitals are not matched", "VIDEO/MP4", "image")
	check("a leading space is not trimmed", " video/mp4", "image")
	check("a type that only contains video", "application/video/mp4", "image")
	check("a web page", "text/html; charset=utf-8", "image")
	check("a GIF is an image, not a gifv", "image/gif", "image")
}

// TestAttachmentToMediaAttachment_Sizes covers the size data sent for partly sized and unsized files
func TestAttachmentToMediaAttachment_Sizes(t *testing.T) {

	check := func(name string, width int, height int, wantOriginal bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			attachment := model.NewAttachment(model.AttachmentObjectTypeUser, primitive.NewObjectID())
			attachment.Width = width
			attachment.Height = height

			result := attachmentToMediaAttachment(attachment)

			require.Equal(t, attachment.AttachmentID.Hex(), result.ID)
			require.NotNil(t, result.Meta, "meta is an empty object, not null")
			require.Equal(t, wantOriginal, result.Meta["original"] != nil)
		})
	}

	check("both sizes", 1, 1, true)
	check("no sizes", 0, 0, false)
	check("only a width", 10, 0, false)
	check("only a height", 0, 10, false)
	check("a negative size", -10, 10, false)

	t.Run("an audio file has no preview", func(t *testing.T) {
		attachment := model.NewAttachment(model.AttachmentObjectTypeUser, primitive.NewObjectID())
		attachment.ContentType = "audio/mpeg"
		attachment.URL = "https://example.com/song.mp3"
		result := attachmentToMediaAttachment(attachment)
		require.Equal(t, "audio", result.Type)
		require.Empty(t, result.PreviewURL)
		require.Equal(t, "https://example.com/song.mp3", result.URL)
	})

	t.Run("a zero attachment is an image with a zero ID and no address", func(t *testing.T) {
		result := attachmentToMediaAttachment(model.NewEmptyAttachment())
		require.Equal(t, object.MediaAttachment{ID: primitive.NilObjectID.Hex(), Type: "image", Meta: map[string]any{}}, result)
	})
}

// TestPostMedia_NoFile confirms a request with no file is refused before the domain is looked up
func TestPostMedia_NoFile(t *testing.T) {

	// A nil server factory panics if it is used, so this also proves nothing is looked up
	media, err := PostMedia(nil)(m2User(), txn.PostMedia{Host: "anything.example", Description: "nothing"})

	require.Equal(t, object.MediaAttachment{}, media)
	require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
	require.Equal(t, "No file was uploaded", derp.Message(err))
}

// TestMedia_UnknownHostAndDatabaseFailure covers the three media endpoints on a host that is not served, and with no database
func TestMedia_UnknownHostAndDatabaseFailure(t *testing.T) {

	live := m2NewDisconnectedLive(t)
	auth := m2User()
	mediaID := primitive.NewObjectID().Hex()

	check := func(name string, code int, message string, call func() (object.MediaAttachment, error)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			media, err := call()
			require.Equal(t, object.MediaAttachment{}, media)
			require.Equal(t, code, derp.ErrorCode(err))
			require.Equal(t, message, derp.Message(err))
		})
	}

	check("uploading to an unknown host", http.StatusMisdirectedRequest, "Unrecognized Domain", func() (object.MediaAttachment, error) {
		return PostMedia(live.server)(auth, txn.PostMedia{Host: "not-served.example", File: m2Upload(t, "a.png", testPNG(t, 2, 2))})
	})

	check("reading from an unknown host", http.StatusMisdirectedRequest, "Unrecognized Domain", func() (object.MediaAttachment, error) {
		return GetMedia(live.server)(auth, txn.GetMedia{Host: "not-served.example", ID: mediaID})
	})

	check("changing on an unknown host", http.StatusMisdirectedRequest, "Unrecognized Domain", func() (object.MediaAttachment, error) {
		return PutMedia(live.server)(auth, txn.PutMedia{Host: "not-served.example", ID: mediaID})
	})

	// data-mongo reports every failed write as a 400, so a lost database reads as the client's mistake
	check("uploading with no database stores the file and then fails", http.StatusBadRequest, "Saving attachment record", func() (object.MediaAttachment, error) {
		return PostMedia(live.server)(auth, txn.PostMedia{Host: live.host, File: m2Upload(t, "a.png", testPNG(t, 2, 2))})
	})

	// With no database every lookup fails, and the handler cannot tell that from "no such media"
	check("reading with no database looks like missing media", http.StatusNotFound, "Loading media", func() (object.MediaAttachment, error) {
		return GetMedia(live.server)(auth, txn.GetMedia{Host: live.host, ID: mediaID})
	})

	check("changing with no database looks like missing media", http.StatusNotFound, "Loading media", func() (object.MediaAttachment, error) {
		return PutMedia(live.server)(auth, txn.PutMedia{Host: live.host, ID: mediaID})
	})

	t.Run("setting a status's media with no database fails", func(t *testing.T) {
		stream := model.NewStream()
		err := setStatusMedia(live.factory, live.m2Session(t), auth, &stream, nil)
		require.Equal(t, "Loading current media", derp.Message(err))
	})
}

// TestMedia_Live uploads, reads and edits media against a real domain, for each kind of caller
func TestMedia_Live(t *testing.T) {

	live := m2NewLive(t)
	session := live.m2Session(t)
	attachments := live.factory.Attachment()

	// upload stores one PNG for a caller and returns it
	upload := func(t *testing.T, auth model.Authorization) object.MediaAttachment {
		t.Helper()
		media, err := PostMedia(live.server)(auth, txn.PostMedia{Host: live.host, File: m2Upload(t, "cat.png", testPNG(t, 40, 30)), Description: "a cat"})
		require.NoError(t, err)
		return media
	}

	// loadRecord reads an attachment record by its ID alone
	loadRecord := func(t *testing.T, mediaID string) model.Attachment {
		t.Helper()
		attachmentID, err := primitive.ObjectIDFromHex(mediaID)
		require.NoError(t, err)
		attachment := model.NewEmptyAttachment()
		require.NoError(t, attachments.Load(session, exp.Equal("_id", attachmentID), &attachment))
		return attachment
	}

	// attach moves an upload onto a new Stream written by the given author, and returns the Stream
	attach := func(t *testing.T, mediaID string, authorID primitive.ObjectID) model.Stream {
		t.Helper()
		stream := model.NewStream()
		stream.AttributedTo.UserID = authorID
		live.m2Save(t, "Stream", &stream)
		attachment := loadRecord(t, mediaID)
		attachment.ObjectType = model.AttachmentObjectTypeStream
		attachment.ObjectID = stream.StreamID
		require.NoError(t, attachments.Save(session, &attachment, "test"))
		return stream
	}

	t.Run("an upload is filed under the caller, with its real type and size", func(t *testing.T) {

		auth := m2User()
		media := upload(t, auth)

		require.Equal(t, "image", media.Type)
		require.Equal(t, "a cat", media.Description)
		require.Equal(t, map[string]any{"original": map[string]any{"width": 40, "height": 30}}, media.Meta)
		require.Equal(t, live.factory.Host()+"/@"+auth.UserID.Hex()+"/attachments/"+media.ID, media.URL)
		require.Equal(t, media.URL, media.PreviewURL)

		record := loadRecord(t, media.ID)
		require.Equal(t, model.AttachmentObjectTypeUser, record.ObjectType)
		require.Equal(t, auth.UserID, record.ObjectID)
		require.Equal(t, mediaCategory, record.Category)
		require.Equal(t, "cat.png", record.Original)
		require.Equal(t, "image/png", record.ContentType)
		require.Zero(t, record.Rank)

		stored, err := afero.ReadFile(live.factory.AttachmentOriginals(), media.ID)
		require.NoError(t, err)
		require.Equal(t, testPNG(t, 40, 30), stored)
	})

	t.Run("a file that only claims to be a picture is typed by its bytes", func(t *testing.T) {

		auth := m2User()
		media, err := PostMedia(live.server)(auth, txn.PostMedia{Host: live.host, File: m2Upload(t, "../../evil.png", []byte("<html><script>alert(1)</script></html>"))})
		require.NoError(t, err)

		// Mastodon has no type for "something else", so even a web page is called an image
		require.Equal(t, "image", media.Type)
		require.Equal(t, map[string]any{}, media.Meta)

		record := loadRecord(t, media.ID)
		require.Equal(t, "text/html; charset=utf-8", record.ContentType)
		require.Equal(t, "evil.png", record.Original, "the multipart reader keeps only the base name")
	})

	t.Run("an empty file is accepted", func(t *testing.T) {
		media, err := PostMedia(live.server)(m2User(), txn.PostMedia{Host: live.host, File: m2Upload(t, "empty.png", nil)})
		require.NoError(t, err)
		require.Equal(t, "text/plain; charset=utf-8", loadRecord(t, media.ID).ContentType)
	})

	t.Run("a caller with no User ID uploads media that belongs to no User", func(t *testing.T) {

		// The Authorizer refuses such a token before it gets here; the handler itself does not check
		media, err := PostMedia(live.server)(model.Authorization{}, txn.PostMedia{Host: live.host, File: m2Upload(t, "cat.png", testPNG(t, 2, 2))})
		require.NoError(t, err)
		require.True(t, loadRecord(t, media.ID).ObjectID.IsZero())

		// Any other caller with no User ID can read it back
		_, err = GetMedia(live.server)(model.Authorization{}, txn.GetMedia{Host: live.host, ID: media.ID})
		require.NoError(t, err)
	})

	t.Run("a description that is too long is refused after the file has been stored", func(t *testing.T) {

		auth := m2User()
		before, err := afero.ReadDir(live.factory.AttachmentOriginals(), "")
		require.NoError(t, err)

		media, err := PostMedia(live.server)(auth, txn.PostMedia{Host: live.host, File: m2Upload(t, "cat.png", testPNG(t, 2, 2)), Description: strings.Repeat("x", 1025)})
		require.Equal(t, object.MediaAttachment{}, media)
		require.Equal(t, "Saving attachment record", derp.Message(err))

		// The file is written before the record is checked, so it is left behind with no record. That looks wrong.
		after, err := afero.ReadDir(live.factory.AttachmentOriginals(), "")
		require.NoError(t, err)
		require.Len(t, after, len(before)+1)
	})

	t.Run("a file header that cannot be opened is an error", func(t *testing.T) {
		media, err := PostMedia(live.server)(m2User(), txn.PostMedia{Host: live.host, File: &multipart.FileHeader{Filename: "ghost.png"}})
		require.Equal(t, object.MediaAttachment{}, media)
		require.Equal(t, "Opening uploaded file", derp.Message(err))
	})

	t.Run("a file that cannot be read is an error", func(t *testing.T) {

		// A large upload is kept in a temporary file. Swapping that file for a folder makes it open and then fail to read.
		t.Setenv("TMPDIR", t.TempDir())

		body := &bytes.Buffer{}
		writer := multipart.NewWriter(body)
		part, err := writer.CreateFormFile("file", "cat.png")
		require.NoError(t, err)
		_, err = part.Write(testPNG(t, 2, 2))
		require.NoError(t, err)
		require.NoError(t, writer.Close())

		request := httptest.NewRequest(http.MethodPost, "/api/v2/media", body)
		request.Header.Set("Content-Type", writer.FormDataContentType())
		require.NoError(t, request.ParseMultipartForm(0))

		spooled, err := filepath.Glob(filepath.Join(os.TempDir(), "multipart-*"))
		require.NoError(t, err)
		require.Len(t, spooled, 1)
		require.NoError(t, os.Remove(spooled[0]))
		require.NoError(t, os.Mkdir(spooled[0], 0o700))

		media, err := PostMedia(live.server)(m2User(), txn.PostMedia{Host: live.host, File: request.MultipartForm.File["file"][0]})
		require.Equal(t, object.MediaAttachment{}, media)
		require.Equal(t, "Reading uploaded file", derp.Message(err))
	})

	t.Run("the uploader can read a pending upload, and nobody else can", func(t *testing.T) {

		auth := m2User()
		media := upload(t, auth)

		mine, err := GetMedia(live.server)(auth, txn.GetMedia{Host: live.host, ID: media.ID})
		require.NoError(t, err)
		require.Equal(t, media, mine)

		for label, caller := range map[string]model.Authorization{
			"another User":   m2User(),
			"a domain owner": {UserID: primitive.NewObjectID(), DomainOwner: true},
			"nobody":         {},
		} {
			theirs, err := GetMedia(live.server)(caller, txn.GetMedia{Host: live.host, ID: media.ID})
			require.Equal(t, object.MediaAttachment{}, theirs, label)
			require.Equal(t, http.StatusNotFound, derp.ErrorCode(err), label)
		}
	})

	t.Run("media IDs that name nothing", func(t *testing.T) {

		auth := m2User()

		_, err := GetMedia(live.server)(auth, txn.GetMedia{Host: live.host, ID: primitive.NewObjectID().Hex()})
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))

		// An ID that is not hex is reported as a server error, not a missing or invalid one. That looks wrong.
		for _, mediaID := range []string{"", "not-an-id", "abc123", "../" + primitive.NewObjectID().Hex(), strings.Repeat("f", 25)} {
			_, err := GetMedia(live.server)(auth, txn.GetMedia{Host: live.host, ID: mediaID})
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err), "media ID %q", mediaID)
			require.Equal(t, "Loading media", derp.Message(err))

			_, err = PutMedia(live.server)(auth, txn.PutMedia{Host: live.host, ID: mediaID})
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err), "media ID %q", mediaID)
		}
	})

	t.Run("an upload in another category is not Mastodon media", func(t *testing.T) {

		auth := m2User()
		icon := model.NewAttachment(model.AttachmentObjectTypeUser, auth.UserID)
		icon.Category = "icon"
		require.NoError(t, attachments.Save(session, &icon, "test"))

		_, err := GetMedia(live.server)(auth, txn.GetMedia{Host: live.host, ID: icon.AttachmentID.Hex()})
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
	})

	t.Run("media on a post is open to its author and a domain owner, and forbidden to others", func(t *testing.T) {

		author := m2User()
		media := upload(t, author)
		attach(t, media.ID, author.UserID)

		mine, err := GetMedia(live.server)(author, txn.GetMedia{Host: live.host, ID: media.ID})
		require.NoError(t, err)
		require.Equal(t, media.ID, mine.ID)

		owner := model.Authorization{UserID: primitive.NewObjectID(), DomainOwner: true}
		_, err = GetMedia(live.server)(owner, txn.GetMedia{Host: live.host, ID: media.ID})
		require.NoError(t, err)

		for label, caller := range map[string]model.Authorization{"another User": m2User(), "nobody": {}} {

			_, err = GetMedia(live.server)(caller, txn.GetMedia{Host: live.host, ID: media.ID})
			require.Equal(t, http.StatusForbidden, derp.ErrorCode(err), label)

			_, err = PutMedia(live.server)(caller, txn.PutMedia{Host: live.host, ID: media.ID, Description: "defaced"})
			require.Equal(t, http.StatusForbidden, derp.ErrorCode(err), label)
		}

		require.Equal(t, "a cat", loadRecord(t, media.ID).Description)
	})

	t.Run("media on a post that no longer exists is not found", func(t *testing.T) {

		author := m2User()
		media := upload(t, author)
		attachment := loadRecord(t, media.ID)
		attachment.ObjectType = model.AttachmentObjectTypeStream
		attachment.ObjectID = primitive.NewObjectID()
		require.NoError(t, attachments.Save(session, &attachment, "test"))

		_, err := GetMedia(live.server)(author, txn.GetMedia{Host: live.host, ID: media.ID})
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
	})

	t.Run("media on a post with no author is forbidden even to a caller with no User ID", func(t *testing.T) {
		media := upload(t, m2User())
		attach(t, media.ID, primitive.NilObjectID)
		_, err := GetMedia(live.server)(model.Authorization{}, txn.GetMedia{Host: live.host, ID: media.ID})
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
	})

	t.Run("the uploader can change the description of pending and attached media", func(t *testing.T) {

		auth := m2User()
		media := upload(t, auth)

		changed, err := PutMedia(live.server)(auth, txn.PutMedia{Host: live.host, ID: media.ID, Description: "a tabby cat"})
		require.NoError(t, err)
		require.Equal(t, "a tabby cat", changed.Description)
		require.Equal(t, media.URL, changed.URL)
		require.Equal(t, "a tabby cat", loadRecord(t, media.ID).Description)

		attach(t, media.ID, auth.UserID)

		changed, err = PutMedia(live.server)(auth, txn.PutMedia{Host: live.host, ID: media.ID})
		require.NoError(t, err)
		require.Empty(t, changed.Description, "an update with no description clears it")
		require.Equal(t, model.AttachmentObjectTypeStream, loadRecord(t, media.ID).ObjectType, "the media stays on its post")
	})

	t.Run("another User cannot change a pending upload", func(t *testing.T) {
		media := upload(t, m2User())
		_, err := PutMedia(live.server)(m2User(), txn.PutMedia{Host: live.host, ID: media.ID, Description: "defaced"})
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
		require.Equal(t, "a cat", loadRecord(t, media.ID).Description)
	})

	t.Run("a description that is too long is refused and the old one kept", func(t *testing.T) {
		auth := m2User()
		media := upload(t, auth)
		changed, err := PutMedia(live.server)(auth, txn.PutMedia{Host: live.host, ID: media.ID, Description: strings.Repeat("x", 1025)})
		require.Equal(t, object.MediaAttachment{}, changed)
		require.Equal(t, "Saving attachment", derp.Message(err))
		require.Equal(t, "a cat", loadRecord(t, media.ID).Description)
	})
}

// TestPostMedia_StoreFailure confirms an upload fails when the file store cannot be written
func TestPostMedia_StoreFailure(t *testing.T) {

	live := m2NewLive(t)

	// A plain file where the store's folder belongs makes every write fail
	require.NoError(t, os.RemoveAll(filepath.Join(live.folder, "attachments")))
	require.NoError(t, os.WriteFile(filepath.Join(live.folder, "attachments"), []byte("in the way"), 0o600))

	auth := m2User()
	media, err := PostMedia(live.server)(auth, txn.PostMedia{Host: live.host, File: m2Upload(t, "cat.png", testPNG(t, 2, 2))})

	require.Equal(t, object.MediaAttachment{}, media)
	require.Equal(t, "Saving uploaded file", derp.Message(err))

	records, err := live.factory.Attachment().QueryByObjectID(live.m2Session(t), model.AttachmentObjectTypeUser, auth.UserID)
	require.NoError(t, err)
	require.Empty(t, records, "no record is saved for a file that was not stored")
}

// TestSetStatusMedia_Live attaches, reorders and removes a post's media against a real domain
func TestSetStatusMedia_Live(t *testing.T) {

	live := m2NewLive(t)
	session := live.m2Session(t)
	attachments := live.factory.Attachment()

	// newUpload saves a pending Mastodon upload for a User
	newUpload := func(t *testing.T, userID primitive.ObjectID) model.Attachment {
		t.Helper()
		attachment := model.NewAttachment(model.AttachmentObjectTypeUser, userID)
		attachment.Category = mediaCategory
		require.NoError(t, attachments.Save(session, &attachment, "test"))
		return attachment
	}

	// newPost saves an empty Stream by an author
	newPost := func(t *testing.T, authorID primitive.ObjectID) model.Stream {
		t.Helper()
		stream := model.NewStream()
		stream.AttributedTo.UserID = authorID
		live.m2Save(t, "Stream", &stream)
		return stream
	}

	// onPost lists the IDs of a Stream's media, in rank order
	onPost := func(t *testing.T, stream model.Stream) []primitive.ObjectID {
		t.Helper()
		current, err := attachments.QueryByObjectID(session, model.AttachmentObjectTypeStream, stream.StreamID)
		require.NoError(t, err)
		slices.SortFunc(current, func(a, b model.Attachment) int { return a.Rank - b.Rank })
		return attachmentIDs(current)
	}

	// pending lists the IDs of a User's unattached uploads
	pending := func(t *testing.T, userID primitive.ObjectID) []primitive.ObjectID {
		t.Helper()
		current, err := attachments.QueryByObjectID(session, model.AttachmentObjectTypeUser, userID)
		require.NoError(t, err)
		return attachmentIDs(current)
	}

	t.Run("uploads are attached in the requested order, then reordered, then removed", func(t *testing.T) {

		auth := m2User()
		stream := newPost(t, auth.UserID)
		first, second, third := newUpload(t, auth.UserID), newUpload(t, auth.UserID), newUpload(t, auth.UserID)

		require.NoError(t, setStatusMedia(live.factory, session, auth, &stream, []string{second.ID(), first.ID(), second.ID()}))
		require.Equal(t, []primitive.ObjectID{second.AttachmentID, first.AttachmentID}, onPost(t, stream), "a repeated ID is attached once")
		require.Equal(t, []primitive.ObjectID{third.AttachmentID}, pending(t, auth.UserID))

		require.NoError(t, setStatusMedia(live.factory, session, auth, &stream, []string{first.ID(), third.ID(), second.ID()}))
		require.Equal(t, []primitive.ObjectID{first.AttachmentID, third.AttachmentID, second.AttachmentID}, onPost(t, stream))

		require.NoError(t, setStatusMedia(live.factory, session, auth, &stream, []string{third.ID()}))
		require.Equal(t, []primitive.ObjectID{third.AttachmentID}, onPost(t, stream))
		require.ElementsMatch(t, []primitive.ObjectID{first.AttachmentID, second.AttachmentID}, pending(t, auth.UserID), "removed media goes back to the author's uploads")

		require.NoError(t, setStatusMedia(live.factory, session, auth, &stream, nil))
		require.Empty(t, onPost(t, stream))
		require.Len(t, pending(t, auth.UserID), 3)
	})

	t.Run("media a domain owner removes goes back to the post's author, not to the owner", func(t *testing.T) {

		author := m2User()
		owner := model.Authorization{UserID: primitive.NewObjectID(), DomainOwner: true}
		stream := newPost(t, author.UserID)
		upload := newUpload(t, author.UserID)

		require.NoError(t, setStatusMedia(live.factory, session, author, &stream, []string{upload.ID()}))
		require.NoError(t, setStatusMedia(live.factory, session, owner, &stream, nil))

		require.Equal(t, []primitive.ObjectID{upload.AttachmentID}, pending(t, author.UserID))
		require.Empty(t, pending(t, owner.UserID))
	})

	t.Run("media removed from a post with no author goes to the caller", func(t *testing.T) {

		auth := m2User()
		stream := newPost(t, primitive.NilObjectID)
		upload := newUpload(t, auth.UserID)

		require.NoError(t, setStatusMedia(live.factory, session, auth, &stream, []string{upload.ID()}))
		require.NoError(t, setStatusMedia(live.factory, session, auth, &stream, nil))
		require.Equal(t, []primitive.ObjectID{upload.AttachmentID}, pending(t, auth.UserID))
	})

	t.Run("another User's upload cannot be attached, and nothing changes", func(t *testing.T) {

		auth := m2User()
		other := m2User()
		stream := newPost(t, auth.UserID)
		mine := newUpload(t, auth.UserID)
		theirs := newUpload(t, other.UserID)

		err := setStatusMedia(live.factory, session, auth, &stream, []string{mine.ID(), theirs.ID()})
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
		require.Equal(t, "Planning media", derp.Message(err))

		require.Empty(t, onPost(t, stream), "the caller's own upload is not attached either")
		require.Equal(t, []primitive.ObjectID{theirs.AttachmentID}, pending(t, other.UserID))
	})

	t.Run("media that is on another post cannot be attached", func(t *testing.T) {

		auth := m2User()
		firstPost := newPost(t, auth.UserID)
		secondPost := newPost(t, auth.UserID)
		upload := newUpload(t, auth.UserID)

		require.NoError(t, setStatusMedia(live.factory, session, auth, &firstPost, []string{upload.ID()}))

		err := setStatusMedia(live.factory, session, auth, &secondPost, []string{upload.ID()})
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
		require.Equal(t, []primitive.ObjectID{upload.AttachmentID}, onPost(t, firstPost))
	})

	t.Run("more media than a status may have is refused", func(t *testing.T) {

		auth := m2User()
		stream := newPost(t, auth.UserID)
		mediaIDs := make([]string, 0, instanceMaxMediaAttachments+1)

		for range instanceMaxMediaAttachments + 1 {
			mediaIDs = append(mediaIDs, newUpload(t, auth.UserID).ID())
		}

		err := setStatusMedia(live.factory, session, auth, &stream, mediaIDs)
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
		require.Empty(t, onPost(t, stream))

		require.NoError(t, setStatusMedia(live.factory, session, auth, &stream, mediaIDs[:instanceMaxMediaAttachments]))
		require.Len(t, onPost(t, stream), instanceMaxMediaAttachments)
	})

	t.Run("media that is already in place is not saved again", func(t *testing.T) {

		auth := m2User()
		stream := newPost(t, auth.UserID)
		upload := newUpload(t, auth.UserID)
		require.NoError(t, setStatusMedia(live.factory, session, auth, &stream, []string{upload.ID()}))

		before := model.NewEmptyAttachment()
		require.NoError(t, attachments.Load(session, exp.Equal("_id", upload.AttachmentID), &before))

		require.NoError(t, setStatusMedia(live.factory, session, auth, &stream, []string{upload.ID()}))

		after := model.NewEmptyAttachment()
		require.NoError(t, attachments.Load(session, exp.Equal("_id", upload.AttachmentID), &after))
		require.Equal(t, before.Journal, after.Journal, "the record's revision does not move")
	})

	// saveInvalid stores a record the Attachment service would refuse, so the next save of it fails
	saveInvalid := func(t *testing.T, attachment *model.Attachment) {
		t.Helper()
		attachment.Description = strings.Repeat("x", 1025)
		live.m2Save(t, "Attachment", attachment)
	}

	t.Run("an upload that cannot be saved stops the attach", func(t *testing.T) {

		auth := m2User()
		stream := newPost(t, auth.UserID)
		upload := newUpload(t, auth.UserID)
		saveInvalid(t, &upload)

		err := setStatusMedia(live.factory, session, auth, &stream, []string{upload.ID()})
		require.Equal(t, "Attaching media to status", derp.Message(err))
		require.Empty(t, onPost(t, stream))
	})

	t.Run("media that cannot be saved stops the removal", func(t *testing.T) {

		auth := m2User()
		stream := newPost(t, auth.UserID)
		upload := newUpload(t, auth.UserID)
		require.NoError(t, setStatusMedia(live.factory, session, auth, &stream, []string{upload.ID()}))

		attached := model.NewEmptyAttachment()
		require.NoError(t, attachments.Load(session, exp.Equal("_id", upload.AttachmentID), &attached))
		saveInvalid(t, &attached)

		err := setStatusMedia(live.factory, session, auth, &stream, nil)
		require.Equal(t, "Removing media from status", derp.Message(err))
		require.Equal(t, []primitive.ObjectID{upload.AttachmentID}, onPost(t, stream))
	})
}

// FuzzSniffMedia confirms any bytes are typed, sized without a panic, and replayed whole
func FuzzSniffMedia(f *testing.F) {

	f.Add([]byte{})
	f.Add([]byte("tiny"))
	f.Add([]byte("<html><script>alert(1)</script></html>"))
	f.Add([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\xff\xff\xff\xff\xff\xff\xff\xff\x08\x06\x00\x00\x00"))
	f.Add([]byte("GIF89a\xff\xff\xff\xff"))
	f.Add(bytes.Repeat([]byte{0xff, 0xd8, 0xff, 0xe0}, 200))

	f.Fuzz(func(t *testing.T, data []byte) {

		reader, contentType, width, height, err := sniffMedia(bytes.NewReader(data))

		require.NoError(t, err)
		require.NotEmpty(t, contentType)
		require.GreaterOrEqual(t, width, 0)
		require.GreaterOrEqual(t, height, 0)
		require.Contains(t, []string{"image", "video", "audio"}, mediaAttachmentType(contentType))

		replayed, err := io.ReadAll(reader)
		require.NoError(t, err)
		require.True(t, bytes.Equal(data, replayed))
	})
}

// FuzzPlanStatusMedia confirms any list of media IDs is refused with a 422 or planned without loss
func FuzzPlanStatusMedia(f *testing.F) {

	known := mediaWithCategory(mediaCategory)

	f.Add(known.ID(), "", "not-an-id")
	f.Add(known.ID(), known.ID(), known.ID())
	f.Add("000000000000000000000000", "ffffffffffffffffffffffff", "\xff")

	f.Fuzz(func(t *testing.T, first string, second string, third string) {

		keep, remove, err := planStatusMedia([]model.Attachment{known}, []string{first, second, third}, unattachedLoader())

		if err != nil {
			require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
			require.Nil(t, keep)
			require.Nil(t, remove)
			return
		}

		require.Len(t, keep, 1, "only the one known attachment can be kept")
		require.Equal(t, known.AttachmentID, keep[0].AttachmentID)
		require.Empty(t, remove)
	})
}
