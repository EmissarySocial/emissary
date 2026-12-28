package mastodon

import (
	"bytes"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestCheckProfileImage confirms only reasonably sized images are accepted as profile pictures
func TestCheckProfileImage(t *testing.T) {

	require.NoError(t, checkProfileImage("image/png", 1024))
	require.NoError(t, checkProfileImage("image/jpeg", profileImageMaxBytes))
	require.NoError(t, checkProfileImage("image/webp", 0))

	require.Error(t, checkProfileImage("text/html; charset=utf-8", 1024), "a page is not an image")
	require.Error(t, checkProfileImage("application/octet-stream", 1024), "unknown bytes are not an image")
	require.Error(t, checkProfileImage("image/png", profileImageMaxBytes+1), "too large")
}

// m1Upload returns an uploaded file as a handler receives it, with the content held in memory
func m1Upload(t *testing.T, filename string, content []byte) *multipart.FileHeader {

	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = part.Write(content)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	form, err := multipart.NewReader(&body, writer.Boundary()).ReadForm(32 << 20)
	require.NoError(t, err)
	t.Cleanup(func() { _ = form.RemoveAll() }) // nothing is on disk for a file held in memory

	return form.File["file"][0]
}

// TestCheckProfileImage_Details confirms the reason and the status of each refusal
func TestCheckProfileImage_Details(t *testing.T) {

	err := checkProfileImage("", 1)
	require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
	require.Equal(t, "Profile pictures must be images", derp.Message(err))

	err = checkProfileImage("image/png", math.MaxInt64)
	require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
	require.Equal(t, "Image is too large", derp.Message(err))

	// The type is checked first, and only by its prefix
	require.Equal(t, "Profile pictures must be images", derp.Message(checkProfileImage("IMAGE/PNG", math.MaxInt64)))
	require.NoError(t, checkProfileImage("image/", -1), "a negative size and an empty subtype both pass")
	require.NoError(t, checkProfileImage("image/svg+xml", 10), "an SVG counts as an image here")
}

// TestProfileImages covers saving and deleting the avatar and header against a real database and file store
func TestProfileImages(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	// attachment returns a User's stored attachment, or reports false when it is gone
	attachment := func(user model.User, attachmentID primitive.ObjectID) (model.Attachment, bool) {
		result := model.NewAttachment(model.AttachmentObjectTypeUser, user.UserID)
		err := site.factory.Attachment().LoadByID(session, model.AttachmentObjectTypeUser, user.UserID, attachmentID, &result)
		return result, err == nil
	}

	t.Run("an avatar is filed as a square icon, with the size read from the file itself", func(t *testing.T) {
		upload := m1Upload(t, "me.txt", testPNG(t, 12, 7))
		require.NoError(t, saveProfileImage(site.factory, session, &alice, upload, profileAvatar, &alice.IconID))
		require.False(t, alice.IconID.IsZero())

		stored, found := attachment(alice, alice.IconID)
		require.True(t, found)
		require.Equal(t, "me.txt", stored.Original)
		require.Equal(t, "image/png", stored.ContentType, "the type comes from the bytes, not the filename")
		require.Equal(t, "icon", stored.Category)
		require.Equal(t, 12, stored.Width)
		require.Equal(t, 7, stored.Height)
		require.Equal(t, 400, stored.Rules.Width)
		require.Equal(t, 400, stored.Rules.Height)
	})

	t.Run("a header is filed as an image of any size", func(t *testing.T) {
		upload := m1Upload(t, "banner.png", testPNG(t, 30, 10))
		require.NoError(t, saveProfileImage(site.factory, session, &alice, upload, profileHeader, &alice.ImageID))

		stored, found := attachment(alice, alice.ImageID)
		require.True(t, found)
		require.Equal(t, "image", stored.Category)
		require.Zero(t, stored.Rules.Width)
		require.Zero(t, stored.Rules.Height)
	})

	t.Run("a new avatar replaces the old one", func(t *testing.T) {
		previous := alice.IconID

		upload := m1Upload(t, "new.png", testPNG(t, 5, 5))
		require.NoError(t, saveProfileImage(site.factory, session, &alice, upload, profileAvatar, &alice.IconID))
		require.NotEqual(t, previous, alice.IconID)

		_, found := attachment(alice, previous)
		require.False(t, found, "the old picture is removed")
		_, found = attachment(alice, alice.IconID)
		require.True(t, found)
	})

	t.Run("a slot that points at nothing is simply replaced", func(t *testing.T) {
		slot := primitive.NewObjectID()
		upload := m1Upload(t, "new.png", testPNG(t, 5, 5))
		require.NoError(t, saveProfileImage(site.factory, session, &bob, upload, profileAvatar, &slot))

		_, found := attachment(bob, slot)
		require.True(t, found)
	})

	t.Run("a file that is not an image is refused, and the slot is left alone", func(t *testing.T) {
		for name, content := range map[string][]byte{
			"page.png":  []byte("<html><body>not an image</body></html>"),
			"empty.png": {},
			"text.png":  []byte("plain text"),
			"pdf.png":   []byte("%PDF-1.4 fake"),
		} {
			slot := alice.IconID
			err := saveProfileImage(site.factory, session, &alice, m1Upload(t, name, content), profileAvatar, &slot)
			require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err), name)
			m1RequireFailure(t, err, "Rejected upload")
			require.Equal(t, alice.IconID, slot)
		}
	})

	t.Run("an image over the size limit is refused by its declared size", func(t *testing.T) {
		upload := m1Upload(t, "big.png", testPNG(t, 5, 5))
		upload.Size = profileImageMaxBytes + 1

		slot := primitive.NilObjectID
		err := saveProfileImage(site.factory, session, &alice, upload, profileAvatar, &slot)
		m1RequireFailure(t, err, "Image is too large")
		require.True(t, slot.IsZero())
	})

	t.Run("an upload whose temporary file is gone cannot be opened", func(t *testing.T) {

		// A form read with no memory allowance keeps its file on disk, where it can go missing
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, err := writer.CreateFormFile("file", "gone.png")
		require.NoError(t, err)
		_, err = part.Write(testPNG(t, 5, 5))
		require.NoError(t, err)
		require.NoError(t, writer.Close())

		form, err := multipart.NewReader(&body, writer.Boundary()).ReadForm(0)
		require.NoError(t, err)
		upload := form.File["file"][0]
		require.NoError(t, form.RemoveAll())

		slot := primitive.NilObjectID
		err = saveProfileImage(site.factory, session, &alice, upload, profileAvatar, &slot)
		m1RequireFailure(t, err, "Opening uploaded file")
	})

	t.Run("a file store that cannot be written fails the upload, and the slot is left alone", func(t *testing.T) {

		// RULE: The superuser may write to any folder, so there is no way to make the store fail
		if os.Geteuid() == 0 {
			t.Skip("Skipping: file permissions do not bind the superuser")
		}

		// lock sets the permissions of every folder the site stores files in
		lock := func(mode os.FileMode) {
			_ = filepath.WalkDir(site.folder, func(path string, entry os.DirEntry, err error) error {
				if err == nil && entry.IsDir() {
					_ = os.Chmod(path, mode) // a folder that will not change only weakens this one case
				}
				return nil
			})
		}

		lock(0o500)
		t.Cleanup(func() { lock(0o700) })

		slot := primitive.NilObjectID
		err := saveProfileImage(site.factory, session, &alice, m1Upload(t, "a.png", testPNG(t, 5, 5)), profileAvatar, &slot)
		lock(0o700)

		m1RequireFailure(t, err, "Saving uploaded file")
		require.True(t, slot.IsZero())
	})

	t.Run("a failing database stores the file and then fails the record", func(t *testing.T) {
		slot := primitive.NilObjectID
		err := saveProfileImage(site.factory, site.deadSession(t), &alice, m1Upload(t, "a.png", testPNG(t, 5, 5)), profileAvatar, &slot)
		m1RequireFailure(t, err, "Saving attachment record")
		require.True(t, slot.IsZero())
	})

	// Store the two attachment IDs on the User, as PatchAccount_UpdateCredentials does after saving them
	require.NoError(t, site.factory.User().Save(session, &alice, "Saved by a test"))

	t.Run("deleting the avatar removes the picture and answers with the credential account", func(t *testing.T) {
		previous := alice.IconID

		account, err := DeleteProfile_Avatar(site.server)(m1Auth(alice), txn.DeleteProfile_Avatar{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, alice.UserID.Hex(), account.ID)
		require.NotNil(t, account.Source, "the answer is the account a client edits from")
		require.Contains(t, account.Avatar, "default-avatar", "the default picture is shown again")

		_, found := attachment(alice, previous)
		require.False(t, found)

		reloaded := model.NewUser()
		require.NoError(t, site.factory.User().LoadByID(session, alice.UserID, &reloaded))
		require.True(t, reloaded.IconID.IsZero())
		require.False(t, reloaded.ImageID.IsZero(), "the header is untouched")

		// Deleting it again is harmless
		_, err = DeleteProfile_Avatar(site.server)(m1Auth(alice), txn.DeleteProfile_Avatar{Host: site.host})
		require.NoError(t, err)
	})

	t.Run("deleting the header removes the banner", func(t *testing.T) {
		previous := alice.ImageID

		account, err := DeleteProfile_Header(site.server)(m1Auth(alice), txn.DeleteProfile_Header{Host: site.host})
		require.NoError(t, err)
		require.Contains(t, account.Header, "default-header")
		require.NotNil(t, account.Source)

		_, found := attachment(alice, previous)
		require.False(t, found)

		_, err = DeleteProfile_Header(site.server)(m1Auth(alice), txn.DeleteProfile_Header{Host: site.host})
		require.NoError(t, err, "deleting it again is harmless")
	})

	t.Run("a User whose picture record is already gone can still clear it", func(t *testing.T) {
		carol := site.user(t, "carol")
		carol.IconID = primitive.NewObjectID()
		carol.ImageID = primitive.NewObjectID()
		m1Save(t, session, "User", &carol)

		_, err := DeleteProfile_Avatar(site.server)(m1Auth(carol), txn.DeleteProfile_Avatar{Host: site.host})
		require.NoError(t, err)

		_, err = DeleteProfile_Header(site.server)(m1Auth(carol), txn.DeleteProfile_Header{Host: site.host})
		require.NoError(t, err)

		stored := model.NewUser()
		require.NoError(t, site.factory.User().LoadByID(session, carol.UserID, &stored))
		require.True(t, stored.IconID.IsZero())
		require.True(t, stored.ImageID.IsZero())
	})

	t.Run("a caller who is not a User is refused", func(t *testing.T) {
		for _, auth := range []model.Authorization{{}, {UserID: primitive.NewObjectID()}} {
			account, err := DeleteProfile_Avatar(site.server)(auth, txn.DeleteProfile_Avatar{Host: site.host})
			m1RequireFailure(t, err, "Loading User")
			require.Equal(t, object.Account{}, account)

			_, err = DeleteProfile_Header(site.server)(auth, txn.DeleteProfile_Header{Host: site.host})
			m1RequireFailure(t, err, "Loading User")
		}
	})

	t.Run("an unknown host is refused", func(t *testing.T) {
		_, err := DeleteProfile_Avatar(site.server)(m1Auth(alice), txn.DeleteProfile_Avatar{Host: "unknown.example"})
		m1RequireFailure(t, err, "Invalid Domain Name")

		_, err = DeleteProfile_Header(site.server)(m1Auth(alice), txn.DeleteProfile_Header{Host: "unknown.example"})
		m1RequireFailure(t, err, "Invalid Domain Name")
	})
}

// FuzzCheckProfileImage confirms an upload passes only as an image within the size limit
func FuzzCheckProfileImage(f *testing.F) {

	f.Add("image/png", int64(1024))
	f.Add("text/html; charset=utf-8", int64(1024))
	f.Add("image/png", int64(profileImageMaxBytes+1))
	f.Add("", int64(-1))
	f.Add("IMAGE/png", int64(0))
	f.Add("\xffimage/", int64(math.MaxInt64))

	f.Fuzz(func(t *testing.T, contentType string, size int64) {

		err := checkProfileImage(contentType, size)
		accepted := strings.HasPrefix(contentType, "image/") && size <= profileImageMaxBytes

		require.Equal(t, accepted, err == nil)

		if err != nil {
			require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
		}
	})
}
