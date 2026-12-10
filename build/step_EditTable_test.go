package build

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/data"
	"github.com/benpate/form"
	"github.com/benpate/form/widget"
	"github.com/benpate/icon"
	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// stubTableIcons is an icon.Provider that names each icon in brackets
type stubTableIcons struct{}

// Get returns the icon's name in brackets. Implements the icon.Provider interface.
func (stubTableIcons) Get(name string) string {
	return "[" + name + "]"
}

// Write writes the icon's name in brackets. Implements the icon.Provider interface.
func (provider stubTableIcons) Write(name string, writer io.Writer) {
	_, _ = io.WriteString(writer, provider.Get(name)) // A test stub has nowhere to report a failed write
}

// stubTableFactory satisfies the Factory interface by embedding it (nil) and overriding only Icons()
type stubTableFactory struct {
	Factory
}

// Icons returns the stubbed icons. Implements the Factory interface.
func (stubTableFactory) Icons() icon.Provider {
	return stubTableIcons{}
}

// stubTableLookups is a form.LookupProvider whose every group is the colors
type stubTableLookups struct{}

// Group returns the colors, whatever name is asked for. Implements the form.LookupProvider interface.
func (stubTableLookups) Group(_ string) form.LookupGroup {
	return stubTableColors{}
}

// stubTableColors is a form.LookupGroup whose labels differ from its values
type stubTableColors struct{}

// Get returns the colors. Implements the form.LookupGroup interface.
func (stubTableColors) Get() []form.LookupCode {
	return []form.LookupCode{
		{Value: "r", Label: "Crimson Red"},
		{Value: "b", Label: "Midnight Blue"},
	}
}

// stubTableBuilder satisfies the Builder interface by embedding it (nil) and overriding only the
// methods StepTableEditor reaches for.
type stubTableBuilder struct {
	Builder
	_request  *http.Request
	_response *httptest.ResponseRecorder
	_user     *model.User
}

// request returns the request being answered. Implements the Builder interface.
func (builder stubTableBuilder) request() *http.Request {
	return builder._request
}

// response returns the recorder that a POST draws into. Implements the Builder interface.
func (builder stubTableBuilder) response() http.ResponseWriter {
	return builder._response
}

// QueryParam returns one value from the request's query string. Implements the Builder interface.
func (builder stubTableBuilder) QueryParam(name string) string {
	return builder._request.URL.Query().Get(name)
}

// actionID returns the action that draws the table. Implements the Builder interface.
func (builder stubTableBuilder) actionID() string {
	return "table"
}

// object returns the User whose links are the table's rows. Implements the Builder interface.
func (builder stubTableBuilder) object() data.Object {
	return builder._user
}

// objectType names the record being edited. Implements the Builder interface.
func (builder stubTableBuilder) objectType() string {
	return "User"
}

// objectID returns the ID of the User being edited. Implements the Builder interface.
func (builder stubTableBuilder) objectID() primitive.ObjectID {
	return builder._user.UserID
}

// schema returns the User schema. Implements the Builder interface.
func (builder stubTableBuilder) schema() schema.Schema {
	return schema.New(model.UserSchema())
}

// factory returns the stubbed factory. Implements the Builder interface.
func (builder stubTableBuilder) factory() Factory {
	return stubTableFactory{}
}

// lookupProvider returns the stubbed lookups. Implements the Builder interface.
func (builder stubTableBuilder) lookupProvider() form.LookupProvider {
	return stubTableLookups{}
}

// newTableStep returns an edit-table step over a User's links, whose name column reads the "colors" lookup
func newTableStep(t *testing.T) StepTableEditor {
	t.Helper()

	widget.UseAll()

	element, err := form.Parse(`{"type":"layout-table", "children":[
		{"type":"select", "path":"name", "label":"Color", "options":{"provider":"colors"}},
		{"type":"text", "path":"profileUrl", "label":"URL"}
	]}`)

	require.NoError(t, err)
	return StepTableEditor{Path: "links", Form: element}
}

// newTableBuilder returns a builder holding two rows, for a request with the given method, query string, and form body
func newTableBuilder(method string, query string, body url.Values) stubTableBuilder {

	request := httptest.NewRequest(method, "/@me/settings-links-form"+query, strings.NewReader(body.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	user := model.NewUser()
	user.Links = []model.PersonLink{
		{Name: "r", ProfileURL: "https://first.example"},
		{Name: "b", ProfileURL: "https://second.example"},
	}

	return stubTableBuilder{_request: request, _response: httptest.NewRecorder(), _user: &user}
}

// TestStepTableEditor_NewTable keeps the lookup provider and every edit control on the table it builds
func TestStepTableEditor_NewTable(t *testing.T) {

	builder := newTableBuilder(http.MethodGet, "", nil)
	s := builder.schema()
	widget := newTableStep(t).newTable(builder, &s)

	require.Equal(t, stubTableLookups{}, widget.LookupProvider)
	require.True(t, widget.CanAdd)
	require.True(t, widget.CanEdit)
	require.True(t, widget.CanDelete)
	require.Equal(t, "links", widget.Path)
	require.Equal(t, "/@me/table", widget.TargetURL)
}

// TestStepTableEditor_Get draws each row's lookup label, and the controls that edit and delete it
func TestStepTableEditor_Get(t *testing.T) {

	var buffer bytes.Buffer
	builder := newTableBuilder(http.MethodGet, "", nil)
	result := applyBehavior(newTableStep(t).Get(builder, &buffer))

	require.Nil(t, result.Error)
	html := buffer.String()

	// Lookup labels come from the builder's provider, in place of the stored codes
	require.Contains(t, html, "Crimson Red")
	require.Contains(t, html, "Midnight Blue")

	// Every row can be edited and deleted
	require.Contains(t, html, "/@me/table?edit=0")
	require.Contains(t, html, "/@me/table?edit=1")
	require.Contains(t, html, "/@me/table?delete=0")
	require.Contains(t, html, "/@me/table?delete=1")
	require.Contains(t, html, "https://first.example")
	require.Contains(t, html, "https://second.example")
}

// TestStepTableEditor_GetEditRow offers every lookup label when a row is opened for editing
func TestStepTableEditor_GetEditRow(t *testing.T) {

	var buffer bytes.Buffer
	builder := newTableBuilder(http.MethodGet, "?edit=1", nil)
	result := applyBehavior(newTableStep(t).Get(builder, &buffer))

	require.Nil(t, result.Error)
	html := buffer.String()

	require.Contains(t, html, `value="r"`)
	require.Contains(t, html, `value="b"`)
	require.Contains(t, html, "Crimson Red")
	require.Contains(t, html, "Midnight Blue")
}

// TestStepTableEditor_PostEdit writes the row, then redraws the table with its labels and controls
func TestStepTableEditor_PostEdit(t *testing.T) {

	builder := newTableBuilder(http.MethodPost, "?edit=0", url.Values{"name": {"b"}, "profileUrl": {"https://changed.example"}})
	result := applyBehavior(newTableStep(t).Post(builder, nil))

	require.Nil(t, result.Error)

	require.Equal(t, "b", builder._user.Links[0].Name)
	require.Equal(t, "https://changed.example", builder._user.Links[0].ProfileURL)
	require.Equal(t, "https://second.example", builder._user.Links[1].ProfileURL)

	html := builder._response.Body.String()
	require.Contains(t, html, "https://changed.example")
	require.NotContains(t, html, "Crimson Red", "row 0 is now blue, so no row is red")
	require.Contains(t, html, "Midnight Blue")
	require.Contains(t, html, "/@me/table?edit=0")
	require.Contains(t, html, "/@me/table?delete=1")
}

// TestStepTableEditor_PostDelete removes the row, then redraws the rows that remain
func TestStepTableEditor_PostDelete(t *testing.T) {

	builder := newTableBuilder(http.MethodPost, "?delete=0", nil)
	result := applyBehavior(newTableStep(t).Post(builder, nil))

	require.Nil(t, result.Error)

	require.Len(t, builder._user.Links, 1)
	require.Equal(t, "https://second.example", builder._user.Links[0].ProfileURL)

	html := builder._response.Body.String()
	require.NotContains(t, html, "https://first.example")
	require.Contains(t, html, "https://second.example")
	require.NotContains(t, html, "Crimson Red")
	require.Contains(t, html, "Midnight Blue")
	require.Contains(t, html, "/@me/table?delete=0")
	require.NotContains(t, html, "/@me/table?delete=1")
}

// TestStepTableEditor_PostBadIndex halts, changing nothing, on an index that is not a row
func TestStepTableEditor_PostBadIndex(t *testing.T) {

	test := func(query string) {
		t.Helper()

		builder := newTableBuilder(http.MethodPost, query, url.Values{"name": {"b"}, "profileUrl": {"https://changed.example"}})
		result := applyBehavior(newTableStep(t).Post(builder, nil))

		require.NotNil(t, result.Error, query)
		require.True(t, result.Halt, query)
		require.Zero(t, builder._response.Body.Len(), query)

		require.Len(t, builder._user.Links, 2, query)
		require.Equal(t, "https://first.example", builder._user.Links[0].ProfileURL, query)
		require.Equal(t, "https://second.example", builder._user.Links[1].ProfileURL, query)
	}

	test("?edit=-1")
	test("?edit=not-a-number")
	test("?delete=-1")
	test("?delete=2")
	test("?delete=99999999999999999999")
	test("?delete=not-a-number")
}

// TestStepTableEditor_PostEditErrorOmitsRecord names the record by ID when a row cannot be set
func TestStepTableEditor_PostEditErrorOmitsRecord(t *testing.T) {

	const passwordHash = "$2a$12$secret-password-hash-for-this-test"

	builder := newTableBuilder(http.MethodPost, "?edit=6", url.Values{"name": {"b"}, "profileUrl": {"https://changed.example"}})
	builder._user.Password = passwordHash
	result := applyBehavior(newTableStep(t).Post(builder, nil))

	// Row 6 is past the schema's six links, so the edit fails
	require.NotNil(t, result.Error)
	require.True(t, result.Halt)
	secretcheck.RequireAbsent(t, result.Error, passwordHash)
}

// TestStepTableEditor_GetTargetURL replaces the last path segment with the action that draws the table
func TestStepTableEditor_GetTargetURL(t *testing.T) {

	test := func(path string, expected string) {
		t.Helper()

		builder := stubTableBuilder{_request: &http.Request{URL: &url.URL{Path: path}}}
		require.Equal(t, expected, newTableStep(t).getTargetURL(builder), "path %q", path)
	}

	test("/@me/settings-links-form", "/@me/table")
	test("/admin/syndication/index", "/admin/syndication/table")
	test("/single", "/table")
	test("/", "/table")
	test("", "table")
}
