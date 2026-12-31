package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/build"
	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/templates"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/form/widget"
	"github.com/benpate/mediaserver"
	"github.com/benpate/rosetta/mapof"
	"github.com/davidscottmills/goeditorjs"
	"github.com/labstack/echo/v4"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// storeTemplate is a page that anyone may view, and that sells its paid files with base-checkout
const storeTemplate = `{
	templateId: "test-store"
	category: "Test"
	model: "Stream"
	extends: ["base-checkout"]
	actions: {
		view: {roles: ["anonymous"], steps: [{do: "view-html"}]}
	}
}`

// newStoreFactory returns a domain that has loaded the real Templates, plus a "test-store" page, and
// the filesystem that holds its original files
func newStoreFactory(t *testing.T) (*service.Factory, data.Session, afero.Fs) {

	t.Helper()

	embedded, err := filepath.Abs("../_embed/templates")
	require.NoError(t, err)

	custom := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(custom, "test-store"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(custom, "test-store", "template.hjson"), []byte(storeTemplate), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(custom, "test-store", "view.html"), []byte("<div>Store</div>"), 0o600))

	// Wire the library services in the order that the server does
	widget.UseAll()
	funcMap := templates.FuncMap(service.NewIcons())
	filesystem := service.NewFilesystem(nil)
	registration := service.NewRegistration(funcMap)
	content := service.NewContent(goeditorjs.NewHTMLEngine())
	widgets := service.NewWidget(funcMap)
	email := service.NewServerEmail(filesystem, funcMap, nil)

	var themes service.Theme
	library := service.NewTemplate(filesystem, &registration, &email, &themes, &widgets, funcMap, nil)
	themes = service.NewTheme(library, &content, funcMap)

	library.Refresh([]mapof.String{
		{"adapter": config.FolderAdapterFile, "location": embedded},
		{"adapter": config.FolderAdapterFile, "location": custom},
	}, false)
	require.Contains(t, library.Names(), "test-store")

	working := mediaserver.NewWorkingDirectory(t.TempDir(), time.Minute, 10)
	t.Cleanup(working.Close)

	factory, session := newReplicaSetFactory(t, hndLibrary{
		content:      &content,
		registration: &registration,
		templates:    library,
		themes:       &themes,
		widgets:      &widgets,
		attachments:  afero.NewMemMapFs(),
		working:      working,
	})

	return factory, session, factory.AttachmentOriginals()
}

// TestGetStreamAttachment_Paid confirms that a file sold through a Stream is sent only to its buyers,
// author, and editors, and the domain owner, while the Stream's other files stay public (BUG-006229)
func TestGetStreamAttachment_Paid(t *testing.T) {

	factory, session, files := newStoreFactory(t)

	authorID, productID, editorsID := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()

	stream := model.NewStream()
	stream.TemplateID = "test-store"
	stream.StateID.Set("default")
	stream.AttributedTo = model.PersonLink{UserID: authorID}
	stream.DefaultAllow = model.Permissions{model.MagicGroupIDAnonymous}
	stream.Groups["editor"] = []primitive.ObjectID{editorsID}
	stream.Products["paid"] = []primitive.ObjectID{productID}
	require.NoError(t, session.Collection("Stream").Save(&stream, "test"))

	// attach stores one file on the Stream
	attach := func(category string) model.Attachment {
		attachment := model.NewAttachment(model.AttachmentObjectTypeStream, stream.StreamID)
		attachment.Category = category
		attachment.Original = category + ".zip"
		require.NoError(t, session.Collection("Attachment").Save(&attachment, "test"))
		require.NoError(t, afero.WriteFile(files, attachment.AttachmentID.Hex(), []byte("contents of "+category), 0o600))
		return attachment
	}

	paid, free := attach("paid"), attach("photos")

	// guest stores an Identity that holds the provided Privileges, and returns its sign-in
	guest := func(privilegeIDs ...primitive.ObjectID) *model.Authorization {
		identity := model.NewIdentity()
		identity.PrivilegeIDs = privilegeIDs
		require.NoError(t, session.Collection("Identity").Save(&identity, "test"))
		result := model.NewAuthorization()
		result.IdentityID = identity.IdentityID
		return &result
	}

	// member returns the sign-in of a User
	member := func(userID primitive.ObjectID, isOwner bool) *model.Authorization {
		result := model.NewAuthorization()
		result.UserID = userID
		result.DomainOwner = isOwner
		return &result
	}

	// editor returns the sign-in of a User in the provided Groups
	editor := func(groupIDs ...primitive.ObjectID) *model.Authorization {
		result := member(primitive.NewObjectID(), false)
		result.GroupIDs = groupIDs
		return result
	}

	// newRequest returns a GET request that is signed in as the visitor, if there is one
	newRequest := func(t *testing.T, path string, visitor *model.Authorization) *http.Request {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, "http://localhost/"+stream.StreamID.Hex()+path, nil)

		if visitor != nil {
			token, err := factory.JWT().NewToken(visitor)
			require.NoError(t, err)
			request.Header.Set("Authorization", "Bearer "+token)
		}

		return request
	}

	// download requests one of the Stream's files
	download := func(t *testing.T, attachment model.Attachment, visitor *model.Authorization) (*httptest.ResponseRecorder, error) {
		t.Helper()
		token := attachment.AttachmentID.Hex()
		recorder := httptest.NewRecorder()
		ctx := echo.New().NewContext(newRequest(t, "/attachments/"+token, visitor), recorder)
		ctx.SetParamNames("attachmentId")
		ctx.SetParamValues(token)
		return recorder, GetStreamAttachment(factory.Steranko(session).Context(ctx), factory, session, &stream)
	}

	tests := map[string]struct {
		visitor *model.Authorization
		status  int // status of the refusal, or zero if the visitor may read the file
	}{
		"anonymous":             {nil, http.StatusUnauthorized},
		"another member":        {member(primitive.NewObjectID(), false), http.StatusForbidden},
		"guest with nothing":    {guest(), http.StatusForbidden},
		"buyer of another item": {guest(primitive.NewObjectID()), http.StatusForbidden},
		"buyer":                 {guest(productID), 0},
		"author":                {member(authorID, false), 0},
		"editor":                {editor(editorsID), 0},
		"editor of other pages": {editor(primitive.NewObjectID()), http.StatusForbidden},
		"domain owner":          {member(primitive.NewObjectID(), true), 0},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {

			// The list of paid files follows the same rule as the files
			if _, err := build.NewStreamWithoutTemplate(factory, session, newRequest(t, "/paid-content", test.visitor), httptest.NewRecorder(), &stream, "paid-content"); test.status != 0 {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}

			recorder, err := download(t, paid, test.visitor)

			if test.status != 0 {
				require.Equal(t, test.status, derp.ErrorCode(err))
				require.Empty(t, recorder.Body.String())
			} else {
				require.NoError(t, err)
				require.Equal(t, "contents of paid", recorder.Body.String())
				require.Equal(t, "private", recorder.Header().Get("Cache-Control"))
			}

			// Everyone may read the file that is not for sale
			recorder, err = download(t, free, test.visitor)
			require.NoError(t, err)
			require.Equal(t, "contents of photos", recorder.Body.String())
			require.NotContains(t, recorder.Header().Get("Cache-Control"), "private")
		})
	}
}
