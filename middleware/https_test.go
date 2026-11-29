package middleware

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// invokeHttpsRedirect runs one request through the middleware and returns the
// response recorder plus a flag indicating whether the request was passed to
// the next handler (true) or short-circuited by the middleware (false).
func invokeHttpsRedirect(t *testing.T, scheme string, host string) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	return invokeHttpsRedirectRaw(t, scheme, "GET /path HTTP/1.1\r\nHost: "+host+"\r\n\r\n")
}

// invokeHttpsRedirectRaw runs one request through the middleware, parsed from its wire
// form the way a server parses it.  httptest.NewRequest fills in URL.Host, which hid BUG-207.
func invokeHttpsRedirectRaw(t *testing.T, scheme string, rawRequest string) (*httptest.ResponseRecorder, bool) {
	t.Helper()

	request, err := http.ReadRequest(bufio.NewReader(strings.NewReader(rawRequest)))
	require.NoError(t, err)

	// A TLS-terminating proxy on a private network, whose X-Forwarded-Proto every
	// echo scheme extractor trusts.  httptest's default peer, 192.0.2.1, is public.
	request.RemoteAddr = "10.0.0.1:1234"

	if scheme == "https" {
		request.Header.Set(echo.HeaderXForwardedProto, "https")
	}

	e := echo.New()
	recorder := httptest.NewRecorder()
	ctx := e.NewContext(request, recorder)

	passed := false
	next := func(_ echo.Context) error {
		passed = true
		return nil
	}

	require.NoError(t, HttpsRedirect(next)(ctx))

	return recorder, passed
}

// TestHttpsRedirect_InsecurePublic verifies that an insecure public request is redirected instead of handled
func TestHttpsRedirect_InsecurePublic(t *testing.T) {

	// An insecure public request is permanently redirected to its HTTPS URL,
	// and does not reach the handler
	recorder, passed := invokeHttpsRedirect(t, "http", "emissary.example")
	require.NotNil(t, recorder)

	require.False(t, passed, "insecure public request must be short-circuited")
	require.Equal(t, http.StatusPermanentRedirect, recorder.Code)
	require.Equal(t, "https://emissary.example/path", recorder.Header().Get("Location"))
	require.Empty(t, recorder.Header().Get("Strict-Transport-Security"))
}

// TestHttpsRedirect_Location verifies that the redirect keeps the host, path, and query of the request
func TestHttpsRedirect_Location(t *testing.T) {

	test := func(rawRequest string, expected string) {
		t.Helper()

		recorder, passed := invokeHttpsRedirectRaw(t, "http", rawRequest)

		require.False(t, passed, "%q must be short-circuited", rawRequest)
		require.Equal(t, http.StatusPermanentRedirect, recorder.Code, "%q", rawRequest)
		require.Equal(t, expected, recorder.Header().Get("Location"), "%q", rawRequest)
	}

	// Origin-form requests, which carry the host only in the Host header
	test("GET / HTTP/1.1\r\nHost: emissary.example\r\n\r\n", "https://emissary.example/")
	test("GET /path?a=1&b=two HTTP/1.1\r\nHost: emissary.example\r\n\r\n", "https://emissary.example/path?a=1&b=two")
	test("GET /a%20b/c%2Fd HTTP/1.1\r\nHost: emissary.example\r\n\r\n", "https://emissary.example/a%20b/c%2Fd")
	test("GET /path HTTP/1.1\r\nHost: emissary.example:8080\r\n\r\n", "https://emissary.example:8080/path")
	test("POST /path HTTP/1.1\r\nHost: emissary.example\r\nContent-Length: 0\r\n\r\n", "https://emissary.example/path")

	// A path that looks like a host stays a path on the requested host
	test("GET //evil.example/path HTTP/1.1\r\nHost: emissary.example\r\n\r\n", "https://emissary.example//evil.example/path")

	// An absolute-form request names its host in the request line
	test("GET http://emissary.example/path?a=1 HTTP/1.1\r\nHost: emissary.example\r\n\r\n", "https://emissary.example/path?a=1")
}

// TestHttpsRedirect_SecurePublic verifies that a secure public request reaches the handler and gets an HSTS header
func TestHttpsRedirect_SecurePublic(t *testing.T) {

	// A secure public request passes through to the handler with the HSTS header set
	recorder, passed := invokeHttpsRedirect(t, "https", "emissary.example")
	require.NotNil(t, recorder)

	require.True(t, passed, "secure public request must reach the handler")
	require.Equal(t, "max-age=63072000", recorder.Header().Get("Strict-Transport-Security"))
}

// TestHttpsRedirect_LocalHosts verifies that local and private hosts are exempt from the redirect and HSTS
func TestHttpsRedirect_LocalHosts(t *testing.T) {

	// Local, loopback, and private hosts are exempt from both the redirect and
	// HSTS, on either scheme — this keeps development environments working
	localHosts := []string{
		"localhost",
		"localhost:8080",
		"emissary.local",
		"myserver.internal",
		"127.0.0.1",
		"192.168.1.10",
		"10.0.0.5",
		"[::1]",
	}

	for _, scheme := range []string{"http", "https"} {
		for _, host := range localHosts {
			recorder, passed := invokeHttpsRedirect(t, scheme, host)
			require.NotNil(t, recorder)

			require.True(t, passed, "%s://%s must pass through untouched", scheme, host)
			require.NotEqual(t, http.StatusPermanentRedirect, recorder.Code, "%s://%s must not be redirected", scheme, host)
			require.Empty(t, recorder.Header().Get("Strict-Transport-Security"), "%s://%s must not receive HSTS", scheme, host)
		}
	}
}
