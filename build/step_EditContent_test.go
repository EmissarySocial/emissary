package build

import (
	"bytes"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/davidscottmills/goeditorjs"
	"github.com/stretchr/testify/require"
)

// StepEditContent must reject a submission whose body exceeds the step's MaxLength BEFORE it
// reaches the database, bounding per-user storage and the size of posts amplified over federation.
// The rejection path halts in errorContentTooLong, which touches only object(), request(), and
// response() -- so a minimal stub builder (no factory/service/session) is enough.

// stubEditContentBuilder is a build.Builder exposing only the three methods that
// StepEditContent.Post reaches on the rejection path.
type stubEditContentBuilder struct {
	Builder
	stream *model.Stream
	req    *http.Request
	res    http.ResponseWriter
}

// object implements the Builder interface, returning this stub's Stream
func (b stubEditContentBuilder) object() data.Object { return b.stream }

// request implements the Builder interface, returning this stub's request
func (b stubEditContentBuilder) request() *http.Request { return b.req }

// response implements the Builder interface, returning this stub's response recorder
func (b stubEditContentBuilder) response() http.ResponseWriter { return b.res }

// editContentFormRequest builds a urlencoded POST carrying the given content in the "content" field.
func editContentFormRequest(content string) *http.Request {

	form := url.Values{"content": {content}}

	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return request
}

// A form submission longer than MaxLength must halt the pipeline without saving.
func TestStepEditContent_Post_RejectsOversizeForm(t *testing.T) {

	stream := model.NewStream()

	builder := stubEditContentBuilder{
		stream: &stream,
		req:    editContentFormRequest(strings.Repeat("a", 50)),
		res:    httptest.NewRecorder(),
	}

	step := StepEditContent{Format: model.ContentFormatHTML, Fieldname: "content", MaxLength: 10}
	behavior := step.Post(builder, io.Discard)

	result := NewPipelineResult()
	behavior(&result)

	require.True(t, result.Halt, "an oversize submission must halt the pipeline")
	require.Empty(t, stream.Content.Raw, "an oversize submission must not be stored")
}

// An EditorJS body (read directly from the request body) longer than MaxLength must also be
// rejected, and the LimitReader must keep an oversized body from being read without bound.
func TestStepEditContent_Post_RejectsOversizeEditorJS(t *testing.T) {

	stream := model.NewStream()

	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("a", 500)))

	builder := stubEditContentBuilder{
		stream: &stream,
		req:    request,
		res:    httptest.NewRecorder(),
	}

	step := StepEditContent{Format: model.ContentFormatEditorJS, MaxLength: 10}
	behavior := step.Post(builder, io.Discard)

	result := NewPipelineResult()
	behavior(&result)

	require.True(t, result.Halt, "an oversize EditorJS submission must halt the pipeline")
	require.Empty(t, stream.Content.Raw, "an oversize EditorJS submission must not be stored")
}

// An empty EditorJS body must be rejected.  EditorJS always posts a JSON document, so an
// empty body means the body was consumed or never sent -- never that the author cleared the
// article -- and storing it would replace good content with nothing.
func TestStepEditContent_Post_RejectsEmptyEditorJS(t *testing.T) {

	stream := model.NewStream()
	stream.Content = model.Content{Format: model.ContentFormatEditorJS, Raw: `{"blocks":[]}`}

	builder := stubEditContentBuilder{
		stream: &stream,
		req:    httptest.NewRequest(http.MethodPost, "/", strings.NewReader("")),
		res:    httptest.NewRecorder(),
	}

	step := StepEditContent{Format: model.ContentFormatEditorJS, MaxLength: 1024}
	behavior := step.Post(builder, io.Discard)

	result := NewPipelineResult()
	behavior(&result)

	require.True(t, result.Halt, "an empty EditorJS submission must halt the pipeline")
	require.Error(t, result.Error, "an empty EditorJS submission must report an error")
	require.Equal(t, `{"blocks":[]}`, stream.Content.Raw, "an empty EditorJS submission must not overwrite the stored content")
}

// An EditorJS body that is not a JSON document must be rejected without touching the stored content
func TestStepEditContent_Post_RejectsInvalidEditorJS(t *testing.T) {

	stream := model.NewStream()
	stream.Content = model.Content{Format: model.ContentFormatEditorJS, Raw: `{"blocks":[]}`}

	builder := stubEditContentBuilder{
		stream: &stream,
		req:    httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"blocks":[`)),
		res:    httptest.NewRecorder(),
	}

	step := StepEditContent{Format: model.ContentFormatEditorJS, MaxLength: 1024}
	behavior := step.Post(builder, io.Discard)

	result := NewPipelineResult()
	behavior(&result)

	require.True(t, result.Halt, "an invalid EditorJS submission must halt the pipeline")
	require.Error(t, result.Error, "an invalid EditorJS submission must report an error")
	require.Equal(t, `{"blocks":[]}`, stream.Content.Raw, "an invalid EditorJS submission must not overwrite the stored content")
}

// POST handlers run inside a MongoDB transaction whose callback is re-run whenever the driver
// sees a transient error, so StepEditContent.Post must be safe to execute more than once for a
// single request.  A second pass must read the same body as the first instead of finding a
// drained stream and treating it as empty content.
//
// The assertion rides on the oversize path because a successful save reaches builder.factory(),
// which this stub cannot provide: an oversize body halts in errorContentTooLong with no Error,
// while a drained body would halt with the empty-body Error instead.  The two are therefore
// distinguishable without a full builder.  The body must be shorter than the read bound
// (MaxLength*4+1 bytes) so that the first attempt consumes it completely -- a body long enough
// to trip the LimitReader would leave bytes behind and hide a missing rewind.
func TestStepEditContent_Post_RewindsBodyForTransactionRetry(t *testing.T) {

	stream := model.NewStream()

	builder := stubEditContentBuilder{
		stream: &stream,
		req:    httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("a", 20))),
		res:    httptest.NewRecorder(),
	}

	step := StepEditContent{Format: model.ContentFormatEditorJS, MaxLength: 10}

	// First attempt: reads the body to EOF, then halts because the content is too long
	firstResult := NewPipelineResult()
	step.Post(builder, io.Discard)(&firstResult)

	require.True(t, firstResult.Halt, "an oversize EditorJS submission must halt the pipeline")
	require.NoError(t, firstResult.Error, "the first attempt must halt on the too-long path")

	// Second attempt (the transaction retry): the body must still be readable
	secondResult := NewPipelineResult()
	step.Post(builder, io.Discard)(&secondResult)

	require.True(t, secondResult.Halt, "the retried submission must halt the pipeline")
	require.NoError(t, secondResult.Error, "a retry must re-read the body, not find it drained and empty")
	require.Empty(t, stream.Content.Raw, "an oversize EditorJS submission must not be stored")
}

/******************************************
 * A Builder That Can Save
 ******************************************/

// hndEditContentFactory satisfies the Factory interface by embedding it (nil) and overriding only Content()
type hndEditContentFactory struct {
	Factory
	content *service.Content
}

// Content returns the Content service under test. Implements the Factory interface.
func (factory hndEditContentFactory) Content() *service.Content { return factory.content }

// hndEditContentService is a ModelService that records each object saved through it
type hndEditContentService struct {
	service.ModelService
	saved []string
	notes []string
	err   error
}

// ObjectSave records the Stream's content and the note, and returns the configured error
func (modelService *hndEditContentService) ObjectSave(_ data.Session, object data.Object, note string) error {

	if stream, isStream := object.(*model.Stream); isStream {
		modelService.saved = append(modelService.saved, stream.Content.Raw)
	}

	modelService.notes = append(modelService.notes, note)
	return modelService.err
}

// hndEditContentBuilder is a Builder that supplies everything StepEditContent reaches, with no database
type hndEditContentBuilder struct {
	Builder
	target       data.Object
	req          *http.Request
	res          http.ResponseWriter
	modelService *hndEditContentService
	executed     *[]string
	executeErr   error
}

// object implements the Builder interface, returning the object being built
func (builder hndEditContentBuilder) object() data.Object { return builder.target }

// request implements the Builder interface
func (builder hndEditContentBuilder) request() *http.Request { return builder.req }

// response implements the Builder interface
func (builder hndEditContentBuilder) response() http.ResponseWriter { return builder.res }

// session implements the Builder interface; the recording service needs none
func (builder hndEditContentBuilder) session() data.Session { return nil }

// service implements the Builder interface, returning the recording service
func (builder hndEditContentBuilder) service() service.ModelService { return builder.modelService }

// factory implements the Builder interface, returning a Factory that holds a real Content service
func (builder hndEditContentBuilder) factory() Factory {

	// The same block handlers that the server's own EditorJS engine registers
	engine := goeditorjs.NewHTMLEngine()
	engine.RegisterBlockHandlers(&goeditorjs.HeaderHandler{}, &goeditorjs.ParagraphHandler{})

	content := service.NewContent(engine)
	return hndEditContentFactory{content: &content}
}

// execute implements the Builder interface, recording the template name and writing a marker
func (builder hndEditContentBuilder) execute(writer io.Writer, name string, _ any) error {

	*builder.executed = append(*builder.executed, name)

	if builder.executeErr != nil {
		return builder.executeErr
	}

	_, err := writer.Write([]byte("rendered:" + name))
	return err
}

// hndNewEditContentBuilder returns a Builder for one Stream and one request, and the recorder behind it
func hndNewEditContentBuilder(stream *model.Stream, request *http.Request) (hndEditContentBuilder, *httptest.ResponseRecorder) {

	recorder := httptest.NewRecorder()

	return hndEditContentBuilder{
		target:       stream,
		req:          request,
		res:          recorder,
		modelService: &hndEditContentService{},
		executed:     &[]string{},
	}, recorder
}

// hndRunBehavior applies a step's behavior to a new PipelineResult; a nil behavior leaves it untouched
func hndRunBehavior(behavior PipelineBehavior) PipelineResult {

	result := NewPipelineResult()

	if behavior != nil {
		behavior(&result)
	}

	return result
}

// hndFailingWriter is a ResponseWriter whose every Write fails
type hndFailingWriter struct {
	header http.Header
	status int
}

// Header implements http.ResponseWriter
func (writer *hndFailingWriter) Header() http.Header { return writer.header }

// WriteHeader implements http.ResponseWriter, recording the status
func (writer *hndFailingWriter) WriteHeader(status int) { writer.status = status }

// Write implements http.ResponseWriter, and always fails
func (writer *hndFailingWriter) Write([]byte) (int, error) { return 0, errHndEditContent }

// hndFailingReader is a request body whose every Read fails
type hndFailingReader struct{}

// Read implements io.Reader, and always fails
func (hndFailingReader) Read([]byte) (int, error) { return 0, errHndEditContent }

// errHndEditContent is the error that every failing double in this file returns
var errHndEditContent = errors.New("forced failure")

/******************************************
 * Get
 ******************************************/

// TestStepEditContent_Get pins when the step draws its template, and what a failed template does
func TestStepEditContent_Get(t *testing.T) {

	t.Run("a step with no Filename draws nothing and continues", func(t *testing.T) {
		stream := model.NewStream()
		builder, _ := hndNewEditContentBuilder(&stream, httptest.NewRequest(http.MethodGet, "/", nil))
		buffer := bytes.Buffer{}

		require.Nil(t, StepEditContent{}.Get(builder, &buffer))
		require.Empty(t, *builder.executed)
		require.Empty(t, buffer.String())
	})

	t.Run("a step with a Filename draws that template into the buffer", func(t *testing.T) {
		stream := model.NewStream()
		builder, recorder := hndNewEditContentBuilder(&stream, httptest.NewRequest(http.MethodGet, "/", nil))
		buffer := bytes.Buffer{}

		require.Nil(t, StepEditContent{Filename: "edit"}.Get(builder, &buffer))
		require.Equal(t, []string{"edit"}, *builder.executed)
		require.Equal(t, "rendered:edit", buffer.String())
		require.Empty(t, recorder.Body.String(), "the step writes to the buffer, never straight to the response")
	})

	t.Run("a template that fails halts the pipeline with the error", func(t *testing.T) {
		stream := model.NewStream()
		builder, _ := hndNewEditContentBuilder(&stream, httptest.NewRequest(http.MethodGet, "/", nil))
		builder.executeErr = errHndEditContent

		result := hndRunBehavior(StepEditContent{Filename: "edit"}.Get(builder, io.Discard))
		require.True(t, result.Halt)
		require.Equal(t, "Executing template", derp.Message(result.Error))
		require.ErrorIs(t, result.Error, errHndEditContent)
		require.False(t, result.FullPage)
	})

	t.Run("Get never reads the object, so any object draws", func(t *testing.T) {
		builder, _ := hndNewEditContentBuilder(nil, httptest.NewRequest(http.MethodGet, "/", nil))
		builder.target = nil

		require.Nil(t, StepEditContent{Filename: "edit"}.Get(builder, io.Discard))
	})
}

/******************************************
 * Post
 ******************************************/

// TestStepEditContent_Post_RequiresAStream confirms that the step refuses any object that is not a Stream
func TestStepEditContent_Post_RequiresAStream(t *testing.T) {

	// check posts to a Builder that holds the given object
	check := func(name string, object data.Object) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			stream := model.NewStream()
			builder, recorder := hndNewEditContentBuilder(&stream, editContentFormRequest("Hello"))
			builder.target = object

			result := hndRunBehavior(StepEditContent{Fieldname: "content"}.Post(builder, io.Discard))
			require.True(t, result.Halt)
			require.Equal(t, "step: EditContent can only be used on a Stream", derp.Message(result.Error))
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(result.Error))
			require.Empty(t, builder.modelService.notes)
			require.Empty(t, recorder.Body.String())
		})
	}

	user := model.NewUser()
	var noStream *model.User

	check("a nil object", nil)
	check("a User", &user)
	check("a nil pointer to another type", noStream)
}

// TestStepEditContent_Post_SavesFormContent confirms that a form field becomes the Stream's content and is saved once
func TestStepEditContent_Post_SavesFormContent(t *testing.T) {

	// check posts one form value in one format, and compares the stored Content
	check := func(name string, format string, raw string, expectedHTML string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			stream := model.NewStream()
			builder, recorder := hndNewEditContentBuilder(&stream, editContentFormRequest(raw))

			step := StepEditContent{Format: format, Fieldname: "content", MaxLength: 1000}
			require.Nil(t, step.Post(builder, io.Discard))

			require.Equal(t, model.Content{Format: format, Raw: raw, HTML: expectedHTML}, stream.Content)
			require.Equal(t, []string{raw}, builder.modelService.saved)
			require.Equal(t, []string{"Content edited"}, builder.modelService.notes)
			require.Empty(t, recorder.Body.String())
			require.Zero(t, stream.EditDate, "an unpublished Stream is not marked as edited")
		})
	}

	check("HTML is stored and sanitized", model.ContentFormatHTML, `<p>Hello</p><script>alert(1)</script>`, `<p>Hello</p>`)
	check("text is escaped", model.ContentFormatText, `a < b`, `<p>a &lt; b</p>`)
	check("an unknown format stores the raw value and no HTML", "BOGUS", `Hello`, ``)
	check("an empty format stores the raw value and no HTML", "", `Hello`, ``)
	check("an empty value is saved when content is not required", model.ContentFormatHTML, ``, ``)
}

// TestStepEditContent_Post_FieldNames pins which form field the step reads
func TestStepEditContent_Post_FieldNames(t *testing.T) {

	t.Run("a field the form does not carry saves empty content", func(t *testing.T) {
		stream := model.NewStream()
		stream.Content = model.Content{Format: model.ContentFormatHTML, Raw: "old", HTML: "old"}
		builder, _ := hndNewEditContentBuilder(&stream, editContentFormRequest("Hello"))

		require.Nil(t, StepEditContent{Format: model.ContentFormatHTML, Fieldname: "body", MaxLength: 100}.Post(builder, io.Discard))
		require.Equal(t, "", stream.Content.Raw, "the old content is replaced with nothing")
		require.Equal(t, []string{""}, builder.modelService.saved)
	})

	t.Run("an empty Fieldname reads the field named by the empty string", func(t *testing.T) {
		stream := model.NewStream()
		builder, _ := hndNewEditContentBuilder(&stream, editContentFormRequest("Hello"))

		require.Nil(t, StepEditContent{Format: model.ContentFormatHTML, MaxLength: 100}.Post(builder, io.Discard))
		require.Equal(t, "", stream.Content.Raw)
	})

	t.Run("the query string supplies the field when the body does not", func(t *testing.T) {
		stream := model.NewStream()
		request := httptest.NewRequest(http.MethodPost, "/?content=FromQuery", strings.NewReader(""))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		builder, _ := hndNewEditContentBuilder(&stream, request)

		require.Nil(t, StepEditContent{Format: model.ContentFormatHTML, Fieldname: "content", MaxLength: 100}.Post(builder, io.Discard))
		require.Equal(t, "FromQuery", stream.Content.Raw)
	})

	t.Run("a repeated field keeps the body's value, which comes first", func(t *testing.T) {
		stream := model.NewStream()
		request := httptest.NewRequest(http.MethodPost, "/?content=FromQuery", strings.NewReader("content=FromBody"))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		builder, _ := hndNewEditContentBuilder(&stream, request)

		require.Nil(t, StepEditContent{Format: model.ContentFormatHTML, Fieldname: "content", MaxLength: 100}.Post(builder, io.Discard))
		require.Equal(t, "FromBody", stream.Content.Raw)
	})
}

// TestStepEditContent_Post_LengthLimit pins the limit at its edges, counted in runes
func TestStepEditContent_Post_LengthLimit(t *testing.T) {

	// checkSaved posts content that fits, and confirms it is stored whole
	checkSaved := func(name string, maxLength int, content string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			stream := model.NewStream()
			builder, recorder := hndNewEditContentBuilder(&stream, editContentFormRequest(content))

			require.Nil(t, StepEditContent{Format: model.ContentFormatHTML, Fieldname: "content", MaxLength: maxLength}.Post(builder, io.Discard))
			require.Equal(t, content, stream.Content.Raw)
			require.Empty(t, recorder.Body.String())
		})
	}

	// checkRefused posts content that is too long, and compares the message written to the compose form
	checkRefused := func(name string, maxLength int, content string, expectedLimit string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			stream := model.NewStream()
			builder, recorder := hndNewEditContentBuilder(&stream, editContentFormRequest(content))

			result := hndRunBehavior(StepEditContent{Format: model.ContentFormatHTML, Fieldname: "content", MaxLength: maxLength}.Post(builder, io.Discard))

			require.True(t, result.Halt)
			require.True(t, result.FullPage)
			require.NoError(t, result.Error)
			require.Empty(t, stream.Content.Raw)
			require.Empty(t, builder.modelService.notes, "nothing is saved")

			require.Equal(t, http.StatusOK, recorder.Code, "htmx discards an error status, so the message rides a 200")
			require.Equal(t, "innerHTML", recorder.Header().Get("HX-Reswap"))
			require.Equal(t, "#outbox-message-error", recorder.Header().Get("HX-Retarget"))
			require.Equal(t, `<span class="text-red">Your post is too long. The maximum length is `+expectedLimit+` characters.</span>`, recorder.Body.String())
		})
	}

	// Each of these is three bytes and one rune
	multibyte := strings.Repeat("\xe2\x82\xac", 10)

	checkSaved("exactly the limit", 10, strings.Repeat("a", 10))
	checkRefused("one past the limit", 10, strings.Repeat("a", 11), "10")
	checkSaved("ten multibyte runes fit a limit of ten", 10, multibyte)
	checkRefused("eleven multibyte runes do not", 10, multibyte+"\xe2\x82\xac", "10")
	checkSaved("a limit of one", 1, "a")
	checkRefused("a limit of one refuses two", 1, "ab", "1")

	// Each invalid byte counts as one rune
	checkSaved("ten invalid bytes fit a limit of ten", 10, strings.Repeat("\xff", 10))
	checkRefused("eleven invalid bytes do not", 10, strings.Repeat("\xff", 11), "10")

	checkSaved("a zero limit falls back to 65536, which fits", 0, strings.Repeat("a", editContentFallbackMaxLength))
	checkRefused("a zero limit refuses 65537", 0, strings.Repeat("a", editContentFallbackMaxLength+1), "65536")
	checkSaved("a negative limit falls back too", -1, strings.Repeat("a", editContentFallbackMaxLength))
	checkRefused("a negative limit refuses 65537", math.MinInt, strings.Repeat("a", editContentFallbackMaxLength+1), "65536")
}

// TestStepEditContent_Post_RequireContent pins which submissions count as empty when content is required
func TestStepEditContent_Post_RequireContent(t *testing.T) {

	step := StepEditContent{Format: model.ContentFormatHTML, Fieldname: "content", MaxLength: 1000, RequireContent: true}

	// checkRefused posts content that is empty once its markup is removed
	checkRefused := func(name string, content string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			stream := model.NewStream()
			stream.Content = model.Content{Format: model.ContentFormatHTML, Raw: "old", HTML: "old"}
			builder, recorder := hndNewEditContentBuilder(&stream, editContentFormRequest(content))

			result := hndRunBehavior(step.Post(builder, io.Discard))

			require.True(t, result.Halt)
			require.True(t, result.FullPage)
			require.NoError(t, result.Error)
			require.Equal(t, "old", stream.Content.Raw, "the stored content is kept")
			require.Empty(t, builder.modelService.notes)

			require.Equal(t, http.StatusOK, recorder.Code)
			require.Equal(t, "innerHTML", recorder.Header().Get("HX-Reswap"))
			require.Equal(t, "#outbox-message-error", recorder.Header().Get("HX-Retarget"))
			require.Equal(t, `<span class="text-red">Please write something before posting.</span>`, recorder.Body.String())
		})
	}

	// checkSaved posts content that has something to show
	checkSaved := func(name string, content string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			stream := model.NewStream()
			builder, _ := hndNewEditContentBuilder(&stream, editContentFormRequest(content))

			require.Nil(t, step.Post(builder, io.Discard))
			require.Equal(t, content, stream.Content.Raw)
		})
	}

	checkRefused("an empty value", "")
	checkRefused("spaces", "   ")
	checkRefused("tabs and newlines", "\t\r\n")
	checkRefused("a line break from a contenteditable field", "<br>")
	checkRefused("an empty paragraph", "<p></p>")
	checkRefused("nested empty markup", "<div><p> <br/> </p></div>")

	checkSaved("one character", "x")
	checkSaved("text inside markup", "<p>Hello</p>")
	checkSaved("a zero", "0")
}

// TestStepEditContent_Post_TooLongIsCheckedBeforeEmpty confirms that a long, blank submission gets the length message
func TestStepEditContent_Post_TooLongIsCheckedBeforeEmpty(t *testing.T) {

	stream := model.NewStream()
	builder, recorder := hndNewEditContentBuilder(&stream, editContentFormRequest(strings.Repeat(" ", 20)))

	step := StepEditContent{Format: model.ContentFormatHTML, Fieldname: "content", MaxLength: 10, RequireContent: true}
	result := hndRunBehavior(step.Post(builder, io.Discard))

	require.True(t, result.Halt)
	require.Contains(t, recorder.Body.String(), "Your post is too long")
}

// TestStepEditContent_Post_SavesEditorJS confirms that an EditorJS body is stored, rendered, and left readable
func TestStepEditContent_Post_SavesEditorJS(t *testing.T) {

	const body = `{"blocks":[{"type":"paragraph","data":{"text":"Hello"}}]}`

	stream := model.NewStream()
	builder, recorder := hndNewEditContentBuilder(&stream, httptest.NewRequest(http.MethodPost, "/?content=FromQuery", strings.NewReader(body)))

	// The Fieldname is not read: EditorJS posts the document as the whole body
	step := StepEditContent{Format: model.ContentFormatEditorJS, Fieldname: "content", MaxLength: 1000}
	require.Nil(t, step.Post(builder, io.Discard))

	require.Equal(t, model.ContentFormatEditorJS, stream.Content.Format)
	require.Equal(t, body, stream.Content.Raw)
	require.Equal(t, "<p>Hello</p>", stream.Content.HTML)
	require.Equal(t, []string{body}, builder.modelService.saved)
	require.Empty(t, recorder.Body.String())

	// The body is put back, so a retried transaction reads it again
	again, err := io.ReadAll(builder.request().Body)
	require.NoError(t, err)
	require.Equal(t, body, string(again))
}

// TestStepEditContent_Post_EditorJSIsNotCheckedAsJSON confirms that any non-empty body is stored as it arrives
func TestStepEditContent_Post_EditorJSIsNotCheckedAsJSON(t *testing.T) {

	reporter := &hndEditContentReporter{}
	derp.SetReporters(reporter)
	t.Cleanup(func() { derp.SetReporters() })

	stream := model.NewStream()
	builder, _ := hndNewEditContentBuilder(&stream, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("not json")))

	require.Nil(t, StepEditContent{Format: model.ContentFormatEditorJS, MaxLength: 1000}.Post(builder, io.Discard))

	// This looks wrong: the step saves a body the editor cannot read back, and only the Content
	// service reports that it could not be rendered
	require.Equal(t, "not json", stream.Content.Raw)
	require.Empty(t, stream.Content.HTML)
	require.Equal(t, []string{"not json"}, builder.modelService.saved)
	require.Equal(t, []string{"Converting EditorJS to HTML"}, reporter.messages)
}

// hndEditContentReporter keeps the message of every error that derp.Report fans out
type hndEditContentReporter struct {
	messages []string
}

// Report records the error's message. Implements derp's plugin interface.
func (reporter *hndEditContentReporter) Report(err error) {
	reporter.messages = append(reporter.messages, derp.Message(err))
}

// TestStepEditContent_Post_EditorJSReadFails confirms that an unreadable body halts the pipeline with the error
func TestStepEditContent_Post_EditorJSReadFails(t *testing.T) {

	stream := model.NewStream()
	stream.Content = model.Content{Format: model.ContentFormatEditorJS, Raw: "old"}

	request := httptest.NewRequest(http.MethodPost, "/", nil)
	request.Body = io.NopCloser(hndFailingReader{})
	builder, _ := hndNewEditContentBuilder(&stream, request)

	result := hndRunBehavior(StepEditContent{Format: model.ContentFormatEditorJS, MaxLength: 1000}.Post(builder, io.Discard))

	require.True(t, result.Halt)
	require.Equal(t, "Reading request data", derp.Message(result.Error))
	require.ErrorIs(t, result.Error, errHndEditContent)
	require.Equal(t, "old", stream.Content.Raw)
	require.Empty(t, builder.modelService.notes)
}

// TestStepEditContent_Post_FormParseFails confirms that a request the form parser refuses halts the pipeline
func TestStepEditContent_Post_FormParseFails(t *testing.T) {

	// check posts a body under one Content-Type and expects the parser to refuse it
	check := func(name string, contentType string, body string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			stream := model.NewStream()
			stream.Content = model.Content{Format: model.ContentFormatHTML, Raw: "old"}

			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
			request.Header.Set("Content-Type", contentType)
			builder, _ := hndNewEditContentBuilder(&stream, request)

			result := hndRunBehavior(StepEditContent{Format: model.ContentFormatHTML, Fieldname: "content", MaxLength: 1000}.Post(builder, io.Discard))

			require.True(t, result.Halt)
			require.Equal(t, "Parsing request data", derp.Message(result.Error))
			require.Equal(t, "old", stream.Content.Raw)
			require.Empty(t, builder.modelService.notes)
		})
	}

	check("a malformed Content-Type", "text/html; charset", "content=Hello")
	check("a percent sign that escapes nothing", "application/x-www-form-urlencoded", "content=%zz")
	check("a multipart form with no boundary", "multipart/form-data", "content=Hello")
}

// TestStepEditContent_Post_SaveFails confirms that a failed save halts the pipeline, after the Stream was changed in memory
func TestStepEditContent_Post_SaveFails(t *testing.T) {

	stream := model.NewStream()
	stream.Content = model.Content{Format: model.ContentFormatHTML, Raw: "old", HTML: "old"}
	builder, recorder := hndNewEditContentBuilder(&stream, editContentFormRequest("new"))
	builder.modelService.err = errHndEditContent

	result := hndRunBehavior(StepEditContent{Format: model.ContentFormatHTML, Fieldname: "content", MaxLength: 1000}.Post(builder, io.Discard))

	require.True(t, result.Halt)
	require.Equal(t, "Saving stream", derp.Message(result.Error))
	require.ErrorIs(t, result.Error, errHndEditContent)
	require.False(t, result.FullPage)
	require.Empty(t, recorder.Body.String())

	// The Stream in memory already holds the new content; the transaction's rollback is what discards it
	require.Equal(t, "new", stream.Content.Raw)
}

// TestStepEditContent_Post_MarksAPublishedStreamEdited confirms that only a changed body sets the edit date
func TestStepEditContent_Post_MarksAPublishedStreamEdited(t *testing.T) {

	// published returns a Stream that followers have received, holding "first version"
	published := func() model.Stream {
		stream := model.NewStream()
		stream.PublishDate = time.Now().Add(-time.Hour).Unix()
		stream.IsOutbox.Set(true)
		stream.Content = model.Content{Format: model.ContentFormatHTML, Raw: "first version", HTML: "first version"}
		return stream
	}

	step := StepEditContent{Format: model.ContentFormatHTML, Fieldname: "content", MaxLength: 1000}

	t.Run("a changed body sets the edit date to now", func(t *testing.T) {
		stream := published()
		builder, _ := hndNewEditContentBuilder(&stream, editContentFormRequest("second version"))
		before := time.Now().Unix()

		require.Nil(t, step.Post(builder, io.Discard))
		require.GreaterOrEqual(t, stream.EditDate, before)
		require.LessOrEqual(t, stream.EditDate, time.Now().Unix())
	})

	t.Run("the same body leaves the edit date alone", func(t *testing.T) {
		stream := published()
		builder, _ := hndNewEditContentBuilder(&stream, editContentFormRequest("first version"))

		require.Nil(t, step.Post(builder, io.Discard))
		require.Zero(t, stream.EditDate)
		require.Equal(t, []string{"first version"}, builder.modelService.saved, "the unchanged body is still saved")
	})

	t.Run("a refused submission leaves the edit date alone", func(t *testing.T) {
		stream := published()
		builder, _ := hndNewEditContentBuilder(&stream, editContentFormRequest(strings.Repeat("a", 2000)))

		hndRunBehavior(step.Post(builder, io.Discard))
		require.Zero(t, stream.EditDate)
	})
}

// TestStepEditContent_ErrorMessages_WriteFails confirms that both inline messages halt the pipeline
// even when the response cannot be written
func TestStepEditContent_ErrorMessages_WriteFails(t *testing.T) {

	reporter := &hndEditContentReporter{}
	derp.SetReporters(reporter)
	t.Cleanup(func() { derp.SetReporters() })

	stream := model.NewStream()

	tooLong := &hndFailingWriter{header: http.Header{}}
	builder, _ := hndNewEditContentBuilder(&stream, editContentFormRequest("Hello"))
	builder.res = tooLong

	result := hndRunBehavior(StepEditContent{}.errorContentTooLong(builder, 10))
	require.True(t, result.Halt)
	require.True(t, result.FullPage)
	require.NoError(t, result.Error, "the failed write is reported, not returned")
	require.Equal(t, http.StatusOK, tooLong.status)
	require.Equal(t, "#outbox-message-error", tooLong.header.Get("HX-Retarget"))

	empty := &hndFailingWriter{header: http.Header{}}
	builder.res = empty

	result = hndRunBehavior(StepEditContent{}.errorEmptyContent(builder))
	require.True(t, result.Halt)
	require.True(t, result.FullPage)
	require.NoError(t, result.Error)
	require.Equal(t, http.StatusOK, empty.status)
	require.Equal(t, "innerHTML", empty.header.Get("HX-Reswap"))

	require.Equal(t, []string{"Writing error message to response", "Writing error message to response"}, reporter.messages)
}

// TestStepEditContent_ErrorContentTooLong_Limits pins the number shown for unusual limits
func TestStepEditContent_ErrorContentTooLong_Limits(t *testing.T) {

	for limit, expected := range map[int]string{0: "0", -5: "-5", 1: "1", math.MaxInt64: "9223372036854775807"} {
		stream := model.NewStream()
		builder, recorder := hndNewEditContentBuilder(&stream, editContentFormRequest(""))

		hndRunBehavior(StepEditContent{}.errorContentTooLong(builder, limit))
		require.Equal(t, `<span class="text-red">Your post is too long. The maximum length is `+expected+` characters.</span>`, recorder.Body.String())
	}
}

// FuzzStepEditContent_Post confirms that any form value is either stored whole or refused for its length
func FuzzStepEditContent_Post(f *testing.F) {

	f.Add("Hello", 10, false)
	f.Add("", 10, true)
	f.Add("<br>", 10, true)
	f.Add(strings.Repeat("a", 11), 10, false)
	f.Add("\xff\xfe", 1, false)
	f.Add("x", 0, true)
	f.Add("x", -1, false)
	f.Add("<script>alert(1)</script>", 100, true)

	f.Fuzz(func(t *testing.T, content string, maxLength int, requireContent bool) {

		stream := model.NewStream()
		builder, recorder := hndNewEditContentBuilder(&stream, editContentFormRequest(content))

		step := StepEditContent{Format: model.ContentFormatHTML, Fieldname: "content", MaxLength: maxLength, RequireContent: requireContent}
		result := hndRunBehavior(step.Post(builder, io.Discard))
		require.NoError(t, result.Error)

		limit := maxLength

		if limit <= 0 {
			limit = editContentFallbackMaxLength
		}

		// Content past the limit is never stored, whatever else is true of it
		if utf8.RuneCountInString(content) > limit {
			require.True(t, result.Halt)
			require.Empty(t, stream.Content.Raw)
			require.Empty(t, builder.modelService.saved)
			require.Contains(t, recorder.Body.String(), "Your post is too long")
			return
		}

		// Anything else is stored whole, or refused as empty
		if result.Halt {
			require.True(t, requireContent)
			require.Empty(t, builder.modelService.saved)
			require.Contains(t, recorder.Body.String(), "Please write something")
			return
		}

		require.Equal(t, content, stream.Content.Raw)
		require.Equal(t, []string{content}, builder.modelService.saved)
		require.NotContains(t, strings.ToLower(stream.Content.HTML), "<script")
	})
}

// executeRecordingBuilder is a stub Builder that records each file it is asked to render
type executeRecordingBuilder struct {
	stubEditContentBuilder
	executed *[]string
}

// execute implements the Builder interface, recording the file name instead of rendering it
func (b executeRecordingBuilder) execute(_ io.Writer, name string, _ any) error {
	*b.executed = append(*b.executed, name)
	return nil
}

// A POST-only step renders nothing on GET, and a step for both methods renders its file
func TestStepEditContent_Get_Method(t *testing.T) {

	test := func(method string, expected []string) {
		executed := []string{}
		builder := executeRecordingBuilder{executed: &executed}
		step := StepEditContent{Filename: "editor", Method: method}

		require.Nil(t, step.Get(builder, io.Discard))
		require.Equal(t, expected, executed, method)
	}

	test("post", []string{})
	test("both", []string{"editor"})
	test("get", []string{"editor"})
}

// A GET-only step continues on POST without reading or saving the submission
func TestStepEditContent_Post_GetOnly(t *testing.T) {

	stream := model.NewStream()

	builder := stubEditContentBuilder{
		stream: &stream,
		req:    editContentFormRequest(strings.Repeat("a", 50)),
		res:    httptest.NewRecorder(),
	}

	step := StepEditContent{Format: model.ContentFormatHTML, Fieldname: "content", MaxLength: 10, Method: "get"}

	require.Nil(t, step.Post(builder, io.Discard), "a GET-only step must continue on POST")
	require.Empty(t, stream.Content.Raw)
}
