package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// PostResetCode must enforce the server-side password policy BEFORE loading the user or hashing the
// password, so that a crafted reset-code POST (which skips the template's validator) cannot set a
// password that is too short. Each refusal answers on the form, before any database work, so a
// zero Factory is enough -- steranko.New's dependencies are stored, never called, on this path.

// resetCodeRequest builds a urlencoded reset-code POST from htmx, carrying the provided password pair.
func resetCodeRequest(password string, password2 string) (*steranko.Context, *httptest.ResponseRecorder) {

	form := url.Values{
		"password":  {password},
		"password2": {password2},
		"userId":    {"000000000000000000000000"},
		"code":      {"reset-code"},
	}

	request := httptest.NewRequest(http.MethodPost, "/signin/reset-code", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")

	recorder := httptest.NewRecorder()
	return &steranko.Context{Context: echo.New().NewContext(request, recorder)}, recorder
}

// A reset-code submission with a password below the policy minimum is refused on the form, with the
// policy's own message, before any database work.
func TestPostResetCode_RejectsShortPassword(t *testing.T) {

	ctx, recorder := resetCodeRequest("a", "a") // 1 character: far below steranko's 8-character default
	factory := &service.Factory{}

	// unusedSession panics on any database work, which the rejection must come before
	err := PostResetCode(ctx, factory, unusedSession{})

	require.NoError(t, err)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "#htmx-response-message", recorder.Header().Get("HX-Retarget"))
	require.Equal(t, `<span class="text-red">Minimum length is 8</span>`, recorder.Body.String())
}

// A reset-code submission whose two entries differ is refused on the form.
func TestPostResetCode_RejectsMismatch(t *testing.T) {

	ctx, recorder := resetCodeRequest("long-enough-1", "long-enough-2")

	err := PostResetCode(ctx, &service.Factory{}, unusedSession{})

	require.NoError(t, err)
	require.Equal(t, "#htmx-response-message", recorder.Header().Get("HX-Retarget"))
	require.Equal(t, `<span class="text-red">Passwords do not match</span>`, recorder.Body.String())
}

// redirectAfterReset sends htmx to the sign-in page through HX-Redirect, and a plain form through a 303.
func TestRedirectAfterReset(t *testing.T) {

	ctx, recorder := resetCodeRequest("", "")
	require.NoError(t, redirectAfterReset(ctx, "/signin?message=password-reset"))
	require.Equal(t, http.StatusNoContent, recorder.Code)
	require.Equal(t, "/signin?message=password-reset", recorder.Header().Get("HX-Redirect"))

	ctx, recorder = resetCodeRequest("", "")
	ctx.Request().Header.Del("HX-Request")
	require.NoError(t, redirectAfterReset(ctx, "/signin?message=password-reset"))
	require.Equal(t, http.StatusSeeOther, recorder.Code)
	require.Equal(t, "/signin?message=password-reset", recorder.Header().Get("Location"))
}

// TestSignInAndReturnTo verifies that signing out to switch accounts returns to the whole page, query included,
// and never to another origin or back into a sign-in loop
func TestSignInAndReturnTo(t *testing.T) {

	// next returns where the sign-in page will send the User afterward
	next := func(value string) string {
		parsed, err := url.Parse(signInAndReturnTo(value))
		require.NoError(t, err)
		require.Equal(t, "/signin", parsed.Path)
		return parsed.Query().Get("next")
	}

	// The query string survives, which the OAuth consent page cannot do without
	require.Equal(t, "/oauth/authorize?client_id=x&scope=read%20write", next("/oauth/authorize?client_id=x&scope=read%20write"))

	// Another origin is reduced to a path on this one
	require.Equal(t, "/x?y=1", next("https://evil.example/x?y=1"))
	require.Equal(t, "/x", next("//evil.example/x"))

	// Loops and garbage go home
	require.Equal(t, "/", next("/signout"))
	require.Equal(t, "/", next("/signin?next=/x"))
	require.Equal(t, "/", next("%zz"))
}

// FuzzSignInAndReturnTo requires every destination to stay on this origin
func FuzzSignInAndReturnTo(f *testing.F) {

	f.Add("/oauth/authorize?client_id=x")
	f.Add("https://evil.example/x")
	f.Add("//evil.example/x")
	f.Add("/\\evil.example")
	f.Add("%zz")

	f.Fuzz(func(t *testing.T, value string) {

		parsed, err := url.Parse(signInAndReturnTo(value))
		require.NoError(t, err)
		require.Equal(t, "/signin", parsed.Path)

		destination := parsed.Query().Get("next")
		require.True(t, strings.HasPrefix(destination, "/"), "destination %q is not a path", destination)

		target, err := url.Parse(destination)
		if err != nil {
			return
		}

		require.Empty(t, target.Host, "destination %q leaves this origin", destination)
	})
}

// TestCalcNextURL pins that sign-in may return to a verify-email link, and to no other sign-in page (BUG-006186)
func TestCalcNextURL(t *testing.T) {

	tests := map[string]string{
		"":                                      "/",
		"/@me":                                  "/@me",
		"https://evil.example.com/@me":          "/@me",
		"/signin":                               "/",
		"/signin/reset-code?userId=1":           "/",
		"/signout":                              "/",
		"/signin/verify-email":                  "/",
		"/signin/verify-email/":                 "/",
		"/signin/verify-email/abc.def.ghi":      "/signin/verify-email/abc.def.ghi",
		"/signin/verify-email/abc.def.ghi?x=1":  "/",
		"/signin/verify-email/abc/../../signin": "/",
		"https://evil.example.com/signin/verify-email/abc": "/signin/verify-email/abc",
	}

	for next, expected := range tests {
		require.Equal(t, expected, calcNextURL(next), "next: %q", next)
	}
}
