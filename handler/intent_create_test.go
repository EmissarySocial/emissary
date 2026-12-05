package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// TestGetIntent_Create_EscapesContent is the regression test for the reported reflected XSS: the
// caller-supplied `content` query param is reflected into the post <textarea>. It must be
// HTML-escaped (InnerText), so a `</textarea>`-prefixed payload cannot break out of the textarea
// and execute in the Emissary origin.
func TestGetIntent_Create_EscapesContent(t *testing.T) {

	// The breakout payload from the bug report.
	const payload = `</textarea><img src=x onerror=alert(document.domain)>`

	request := httptest.NewRequest(http.MethodGet, "/@me/intent/create?content="+url.QueryEscape(payload), nil)
	recorder := httptest.NewRecorder()
	ctx := &steranko.Context{Context: echo.New().NewContext(request, recorder)}

	// GetIntent_Create renders from ctx + user only (no factory/session access on the GET path).
	user := model.NewUser()
	user.Username = "victim"
	user.ProfileURL = "https://example.com/@victim"

	require.Nil(t, GetIntent_Create(ctx, nil, nil, &user))

	body := recorder.Body.String()

	// The breakout markup must NOT appear raw...
	require.NotContains(t, body, "<img src=x onerror", "content broke out of the textarea (reflected XSS)")
	require.NotContains(t, body, "</textarea><img", "content closed the textarea early")

	// ...it must appear HTML-escaped instead.
	require.Contains(t, body, "&lt;/textarea&gt;", "content was not HTML-escaped")
	require.Contains(t, body, "&lt;img src=x onerror", "content was not HTML-escaped")
}

// hndIntentUser returns the signed-in User that the intent pages are drawn for
func hndIntentUser() model.User {

	user := model.NewUser()
	user.Username = "alice"
	user.DisplayName = "Alice"
	user.ProfileURL = "https://example.com/@alice"

	return user
}

// TestGetIntent_Create_Page pins the whole page, byte for byte, for a request that names every value
func TestGetIntent_Create_Page(t *testing.T) {

	user := hndIntentUser()
	target := "/@me/intent/create?content=Hi&inReplyTo=https://r.example/1&on-success=/done&on-cancel=/back&name=N&summary=S"
	ctx, recorder := hndContext(http.MethodGet, target, "", "")

	require.NoError(t, GetIntent_Create(ctx, nil, nil, &user))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "text/html; charset=UTF-8", recorder.Header().Get(echo.HeaderContentType))

	// The name and summary are read from the query and then dropped: the form has no input for either
	expected := `<html><head>` +
		`<link rel="stylesheet" href="/.themes/global/stylesheet">` +
		`<link rel="stylesheet" href="/.themes/default/stylesheet">` +
		`<script src="/.themes/global/resources/htmx-1.9.12/htmx.min.js"></script>` +
		`</head><body><form method="POST" action="/@me/intent/create">` +
		`<input type="hidden" name="inReplyTo" value="https://r.example/1">` +
		`<input type="hidden" name="on-success" value="/done">` +
		`<input type="hidden" name="on-cancel" value="/back">` +
		`<div class="flex-column flex-align-stretch padding" style="height:100vh; max-height:100vh">` +
		`<div class="flex-shrink-0 flex-row flex-align-stretch margin-bottom">` +
		`<div class="width-32"><img class="circle width-32 flex-shrink-0"></div>` +
		`<div class="flex-grow"><div class="text-xs text-gray margin-none">Signed In As:</div>` +
		`<a href="https://example.com/@alice" target="_blank" class="bold text-plain text-sm">@alice@example.com</a></div>` +
		`<span class="button text-sm" data-hx-post="/signout?next=%2F%40me%2Fintent%2Fcreate%3Fcontent%3DHi%26inReplyTo%3Dhttps%3A%2F%2Fr.example%2F1%26on-success%3D%2Fdone%26on-cancel%3D%2Fback%26name%3DN%26summary%3DS" data-hx-swap="none">Sign Out</span></div>` +
		`<textarea name="content" class="flex-grow-1 margin-vertical width-100%" autofocus="true" style="height:100%">Hi</textarea>` +
		`<div class="flex-shrink-0"><button type="submit" class="primary" tabIndex="0">Create New Post</button>` +
		`<a href="/@me/intent/continue?url=%2Fback" class="button" tabIndex="0">Cancel</a></div>` +
		`</div></form></body></html>`

	require.Equal(t, expected, recorder.Body.String())
}

// TestGetIntent_Create_Defaults confirms that a request with no values cancels to the User's own page
func TestGetIntent_Create_Defaults(t *testing.T) {

	user := hndIntentUser()
	ctx, recorder := hndContext(http.MethodGet, "/@me/intent/create", "", "")

	require.NoError(t, GetIntent_Create(ctx, nil, nil, &user))

	body := recorder.Body.String()
	require.Contains(t, body, `<input type="hidden" name="inReplyTo" value="">`)
	require.Contains(t, body, `<input type="hidden" name="on-success" value="">`)
	require.Contains(t, body, `<input type="hidden" name="on-cancel" value="">`, "the hidden input keeps the empty value, not the default")
	require.Contains(t, body, `<a href="/@me/intent/continue?url=%2F%40me" class="button" tabIndex="0">Cancel</a>`)
	require.Contains(t, body, `style="height:100%"></textarea>`)
}

// TestGetIntent_Create_EscapesEveryValue confirms that no caller-supplied value leaves its attribute or element
func TestGetIntent_Create_EscapesEveryValue(t *testing.T) {

	const payload = `"><script>alert(1)</script>`

	// check requests the page with the payload in one parameter, and looks for the raw markup
	check := func(parameter string) {
		t.Helper()
		t.Run(parameter, func(t *testing.T) {
			user := hndIntentUser()
			ctx, recorder := hndContext(http.MethodGet, "/@me/intent/create?"+parameter+"="+url.QueryEscape(payload), "", "")

			require.NoError(t, GetIntent_Create(ctx, nil, nil, &user))
			require.NotContains(t, recorder.Body.String(), "<script>alert(1)</script>")
			require.Equal(t, 1, strings.Count(recorder.Body.String(), "<script"), "the htmx script is the only one")
		})
	}

	check("content")
	check("inReplyTo")
	check("on-success")
	check("on-cancel")
	check("name")
	check("summary")
	check("type")
}

// TestGetIntent_Create_CancelTargets pins how the Cancel link carries each kind of on-cancel value
func TestGetIntent_Create_CancelTargets(t *testing.T) {

	// check requests the page with one on-cancel value and compares the Cancel link's address
	check := func(name string, onCancel string, expectedHref string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			user := hndIntentUser()
			ctx, recorder := hndContext(http.MethodGet, "/@me/intent/create?on-cancel="+url.QueryEscape(onCancel), "", "")

			require.NoError(t, GetIntent_Create(ctx, nil, nil, &user))
			require.Contains(t, recorder.Body.String(), `<a href="`+expectedHref+`" class="button" tabIndex="0">Cancel</a>`)
		})
	}

	// The value is never checked here: the continue page it links to decides whether it is safe
	check("a local path", "/back", "/@me/intent/continue?url=%2Fback")
	check("the close directive", "(close)", "/@me/intent/continue?url=%28close%29")
	check("another website", "https://evil.example/x?y=1", "/@me/intent/continue?url=https%3A%2F%2Fevil.example%2Fx%3Fy%3D1")
	check("a script address", "javascript:alert(1)", "/@me/intent/continue?url=javascript%3Aalert%281%29")
	check("whitespace is a value, so the default is not used", " ", "/@me/intent/continue?url=+")
}

// TestGetIntent_Create_BindFailure confirms that a body echo cannot bind is returned as an error
func TestGetIntent_Create_BindFailure(t *testing.T) {

	user := hndIntentUser()
	ctx, recorder := hndContext(http.MethodGet, "/@me/intent/create", echo.MIMEApplicationJSON, `{bad`)

	err := GetIntent_Create(ctx, nil, nil, &user)
	require.Equal(t, "Reading form data", derp.Message(err))
	require.Empty(t, recorder.Body.String())

	// This looks wrong: a malformed request is the caller's fault, and is reported as a server error
	require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
}

// TestPostIntent_Create_BindFailure confirms that a body echo cannot bind stops the post before anything is read
func TestPostIntent_Create_BindFailure(t *testing.T) {

	user := hndIntentUser()

	// The nil Factory and session are the proof that nothing past the binding runs
	for name, contentType := range map[string]string{"malformed JSON": echo.MIMEApplicationJSON, "an unknown content type": "text/plain"} {
		ctx, recorder := hndContext(http.MethodPost, "/@me/intent/create", contentType, `{bad`)

		err := PostIntent_Create(ctx, nil, nil, &user)
		require.Equal(t, "Reading form data", derp.Message(err), name)
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err), name)
		require.Empty(t, recorder.Body.String(), name)

		// This looks wrong: the error names the GET handler, whose location constant was copied
		require.Contains(t, err.Error(), "handler.GetIntent_Create", name)
	}
}

// TestPostIntent_Create_PublishFails confirms that a post whose Template is missing saves nothing and returns the error
func TestPostIntent_Create_PublishFails(t *testing.T) {

	session, database := hndNewSession(t)
	factory := hndNewFactory(t, "example.com")
	user := hndIntentUser()

	// This domain's Template library is empty, so the default "outbox-message" Template is not found
	form := url.Values{"content": {"Hello"}, "name": {"Title"}, "summary": {"Summary"}, "inReplyTo": {"https://r.example/1"}, "on-success": {"/done"}}
	ctx, recorder := hndContext(http.MethodPost, "/@me/intent/create", echo.MIMEApplicationForm, form.Encode())

	err := PostIntent_Create(ctx, factory, session, &user)
	require.Equal(t, "Publishing stream", derp.Message(err))
	require.Equal(t, "Template not found", derp.RootMessage(err))
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
	require.Empty(t, recorder.Body.String(), "the continue page is written only after a publish")

	count, err := database.Collection("Stream").CountDocuments(context.Background(), bson.M{})
	require.NoError(t, err)
	require.Zero(t, count)

	// NOT COVERED: a post that publishes, and the continue page it answers with. Publishing needs
	// a loaded Template library, which only package main's embedded files can build.
}

// FuzzGetIntent_Create confirms that no query values break out of the page's markup
func FuzzGetIntent_Create(f *testing.F) {

	f.Add("Hi", "https://r.example/1", "/done", "/back")
	f.Add("", "", "", "")
	f.Add(`</textarea><img src=x onerror=alert(1)>`, `"><script>`, "javascript:alert(1)", "(close)")
	f.Add("\xff\xfe", "\x00", "'", "<!--")

	f.Fuzz(func(t *testing.T, content string, inReplyTo string, onSuccess string, onCancel string) {

		query := url.Values{"content": {content}, "inReplyTo": {inReplyTo}, "on-success": {onSuccess}, "on-cancel": {onCancel}}
		user := hndIntentUser()
		ctx, recorder := hndContext(http.MethodGet, "/@me/intent/create?"+query.Encode(), "", "")

		require.NoError(t, GetIntent_Create(ctx, nil, nil, &user))

		// The page keeps its one form, one textarea and one script, whatever the values hold
		body := recorder.Body.String()
		require.Equal(t, 1, strings.Count(body, "<form"))
		require.Equal(t, 1, strings.Count(body, "<textarea"))
		require.Equal(t, 1, strings.Count(body, "</textarea>"))
		require.Equal(t, 1, strings.Count(body, "<script"))
		require.Equal(t, 3, strings.Count(body, "<input"))
		require.True(t, strings.HasSuffix(body, "</div></form></body></html>"))
	})
}
