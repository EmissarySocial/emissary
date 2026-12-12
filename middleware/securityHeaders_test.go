package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// securityHeadersServer returns an echo server wired like main(): SecurityHeaders first, then HttpsRedirect
func securityHeadersServer() *echo.Echo {

	e := echo.New()
	e.Pre(SecurityHeaders())
	e.Pre(HttpsRedirect)

	e.GET("/page", func(ctx echo.Context) error {
		return ctx.String(http.StatusOK, "page")
	})

	// A handler that replaces the frame policy, as the set-frame-policy step does
	e.GET("/embed", func(ctx echo.Context) error {
		header := ctx.Response().Header()
		header.Set("Content-Security-Policy", "frame-ancestors *")
		header.Del("X-Frame-Options")
		return ctx.String(http.StatusOK, "embed")
	})

	return e
}

// serveSecurityHeaders sends one request through securityHeadersServer
func serveSecurityHeaders(t *testing.T, host string, path string, https bool) *httptest.ResponseRecorder {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Host = host
	request.RemoteAddr = "10.0.0.1:1234"

	if https {
		request.Header.Set(echo.HeaderXForwardedProto, "https")
	}

	recorder := httptest.NewRecorder()
	securityHeadersServer().ServeHTTP(recorder, request)
	return recorder
}

// requireDefaultSecurityHeaders asserts the four default headers, and the absence of the deprecated XSS header
func requireDefaultSecurityHeaders(t *testing.T, header http.Header) {
	t.Helper()
	require.Equal(t, "nosniff", header.Get("X-Content-Type-Options"))
	require.Equal(t, "SAMEORIGIN", header.Get("X-Frame-Options"))
	require.Equal(t, "frame-ancestors 'self'", header.Get("Content-Security-Policy"))
	require.Equal(t, "strict-origin-when-cross-origin", header.Get("Referrer-Policy"))
	require.Empty(t, header.Values("X-XSS-Protection"))
}

// TestSecurityHeaders_Defaults verifies that every kind of response carries the default headers
func TestSecurityHeaders_Defaults(t *testing.T) {

	cases := []struct {
		name   string
		host   string
		path   string
		https  bool
		status int
	}{
		{name: "local page", host: "localhost", path: "/page", status: http.StatusOK},
		{name: "public page", host: "emissary.social", path: "/page", https: true, status: http.StatusOK},
		{name: "not found", host: "localhost", path: "/missing", status: http.StatusNotFound},
		{name: "https redirect", host: "emissary.social", path: "/page", status: http.StatusPermanentRedirect},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := serveSecurityHeaders(t, testCase.host, testCase.path, testCase.https)
			require.Equal(t, testCase.status, recorder.Code)
			requireDefaultSecurityHeaders(t, recorder.Header())
		})
	}
}

// TestSecurityHeaders_HSTSFromHttpsRedirectOnly verifies that HSTS keeps HttpsRedirect's value
func TestSecurityHeaders_HSTSFromHttpsRedirectOnly(t *testing.T) {
	recorder := serveSecurityHeaders(t, "emissary.social", "/page", true)
	require.Equal(t, []string{"max-age=63072000"}, recorder.Header().Values("Strict-Transport-Security"))
}

// TestSecurityHeaders_HandlerOverride verifies that a handler can replace the frame policy
func TestSecurityHeaders_HandlerOverride(t *testing.T) {
	recorder := serveSecurityHeaders(t, "localhost", "/embed", false)
	header := recorder.Header()

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "frame-ancestors *", header.Get("Content-Security-Policy"))
	require.Empty(t, header.Values("X-Frame-Options"))
	require.Equal(t, "nosniff", header.Get("X-Content-Type-Options"))
	require.Equal(t, "strict-origin-when-cross-origin", header.Get("Referrer-Policy"))
}
