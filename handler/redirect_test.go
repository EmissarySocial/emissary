package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// TestRedirectTo confirms that every request is sent to the fixed location with a 303
func TestRedirectTo(t *testing.T) {

	// check builds one handler and requests it
	check := func(name string, location string, method string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx := echo.New().NewContext(httptest.NewRequest(method, "/admin?next=https://evil.example", nil), recorder)

			require.NoError(t, RedirectTo(location)(ctx))
			require.Equal(t, http.StatusSeeOther, recorder.Code)
			require.Equal(t, location, recorder.Header().Get(echo.HeaderLocation))
			require.Empty(t, recorder.Body.String())
		})
	}

	check("the admin landing page", "/admin/domain/index", http.MethodGet)
	check("a HEAD request", "/admin/domain/index", http.MethodHead)
	check("a POST request is also answered 303", "/admin/domain/index", http.MethodPost)
	check("an absolute location is used as it is", "https://other.example/path?q=1#frag", http.MethodGet)
	check("an empty location is sent empty", "", http.MethodGet)
	check("a location with spaces is not encoded", "/a b", http.MethodGet)
}

// TestRedirectTo_HandlersAreIndependent confirms that two handlers each keep their own location
func TestRedirectTo_HandlersAreIndependent(t *testing.T) {

	first := RedirectTo("/first")
	second := RedirectTo("/second")
	e := echo.New()

	firstRecorder := httptest.NewRecorder()
	require.NoError(t, first(e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), firstRecorder)))

	secondRecorder := httptest.NewRecorder()
	require.NoError(t, second(e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), secondRecorder)))

	require.Equal(t, "/first", firstRecorder.Header().Get(echo.HeaderLocation))
	require.Equal(t, "/second", secondRecorder.Header().Get(echo.HeaderLocation))
}

// hndRedirectTag calls RedirectTag with the provided value as the route's "tag" parameter
func hndRedirectTag(tag string) *httptest.ResponseRecorder {

	recorder := httptest.NewRecorder()
	ctx := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/tags/x", nil), recorder)
	ctx.SetParamNames("tag")
	ctx.SetParamValues(tag)

	// RedirectTag returns only what ctx.Redirect returns, which is nil for a 303
	_ = RedirectTag(ctx)
	return recorder
}

// TestRedirectTag pins the search address that each hashtag is sent to
func TestRedirectTag(t *testing.T) {

	// check redirects one tag and compares the Location header
	check := func(name string, tag string, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			recorder := hndRedirectTag(tag)
			require.Equal(t, http.StatusSeeOther, recorder.Code)
			require.Equal(t, expected, recorder.Header().Get(echo.HeaderLocation))
		})
	}

	check("a plain tag", "cats", "/search?q=%23cats")
	check("an empty tag searches for a bare hash", "", "/search?q=%23")
	check("a tag that already has a hash gets a second one", "#cats", "/search?q=%23%23cats")
	check("mixed case is kept", "CatsOfMastodon", "/search?q=%23CatsOfMastodon")
	check("a space becomes a plus", "big cats", "/search?q=%23big+cats")
	check("an ampersand cannot add a parameter", "cats&admin=1", "/search?q=%23cats%26admin%3D1")
	check("a slash cannot change the path", "../../admin", "/search?q=%23..%2F..%2Fadmin")
	check("a newline cannot split the header", "cats\r\nSet-Cookie: x=1", "/search?q=%23cats%0D%0ASet-Cookie%3A+x%3D1")
	check("unicode is percent-encoded", "caf"+string(rune(0xe9)), "/search?q=%23caf%C3%A9")
	check("invalid UTF-8 is percent-encoded byte for byte", "\xff\xfe", "/search?q=%23%FF%FE")
	check("an absolute address stays inside the query", "https://evil.example", "/search?q=%23https%3A%2F%2Fevil.example")
	check("a long tag is not shortened", strings.Repeat("a", 5000), "/search?q=%23"+strings.Repeat("a", 5000))
}

// TestRedirectTag_ThroughTheRouter confirms that the route's own decoding reaches the handler
func TestRedirectTag_ThroughTheRouter(t *testing.T) {

	e := echo.New()
	e.GET("/tags/:tag", RedirectTag)

	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/tags/big%20cats", nil))

	require.Equal(t, http.StatusSeeOther, recorder.Code)
	require.Equal(t, "/search?q=%23big+cats", recorder.Header().Get(echo.HeaderLocation))
}

// FuzzRedirectTag confirms that any tag stays inside the one query parameter of the search page
func FuzzRedirectTag(f *testing.F) {

	for _, tag := range []string{"", "cats", "#cats", "big cats", "cats&admin=1", "../../admin", "cats\r\nSet-Cookie: x=1", "\xff\xfe", "https://evil.example", "%00", "?q=", "a#b"} {
		f.Add(tag)
	}

	f.Fuzz(func(t *testing.T, tag string) {

		recorder := hndRedirectTag(tag)
		require.Equal(t, http.StatusSeeOther, recorder.Code)

		location := recorder.Header().Get(echo.HeaderLocation)
		require.True(t, strings.HasPrefix(location, "/search?q=%23"), location)
		require.NotContains(t, location, "\n")
		require.NotContains(t, location, "\r")

		// The address parses, has the one parameter, and that parameter is the hash and the tag
		parsed, err := url.Parse(location)
		require.NoError(t, err)
		require.Equal(t, "/search", parsed.Path)
		require.Empty(t, parsed.Host)

		query, err := url.ParseQuery(parsed.RawQuery)
		require.NoError(t, err)
		require.Len(t, query, 1)
		require.Equal(t, "#"+tag, query.Get("q"))
	})
}
