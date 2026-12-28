package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/server"
	"github.com/benpate/derp"
	"github.com/benpate/derp/reporters"
	"github.com/benpate/rosetta/mapof"
	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// TestErrorHandler_EchoHTTPError confirms that Echo's own routing errors (*echo.HTTPError) are
// surfaced with their real status code instead of being flattened to a generic 500.
func TestErrorHandler_EchoHTTPError(t *testing.T) {

	// The BUG-003209 family: unsupported methods (PUT/PATCH/TRACE) answered 500, not 405.
	testCases := []struct {
		name       string
		err        error
		expectCode int
	}{
		{"MethodNotAllowed", echo.ErrMethodNotAllowed, http.StatusMethodNotAllowed},
		{"NotFound", echo.ErrNotFound, http.StatusNotFound},
		{"BadRequest", echo.ErrBadRequest, http.StatusBadRequest},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {

			e := echo.New()
			request := httptest.NewRequest(http.MethodPut, "/@qatester", nil)
			request.Host = "example.com" // Non-local host so we hit the plain (non-dump) response path
			recorder := httptest.NewRecorder()
			ctx := e.NewContext(request, recorder)

			errorHandler(testCase.err, ctx)

			require.Equal(t, testCase.expectCode, recorder.Code)
		})
	}
}

// TestErrorHandler_SignedRequestIsNotRedirected pins the second half of BUG-20: a refusal only
// helps if it REACHES the peer, and a 303 to /signin reads as success to a machine.
func TestErrorHandler_SignedRequestIsNotRedirected(t *testing.T) {

	testCases := []struct {
		name       string
		signature  string
		accept     string
		expectCode int
	}{
		// The case the redirect used to swallow: signed, but with no ActivityPub Accept header, so
		// handleActivityPubError declines it. A peer with a misconfigured Accept is exactly the
		// population BUG-20 is meant to diagnose.
		{"SignedWithoutAcceptHeader", `keyId="https://remote.example/@alice#main-key",signature="AAAA"`, "", http.StatusUnauthorized},

		// Signed AND asking for ActivityPub: already handled as JSON, and must stay that way.
		{"SignedActivityPub", `keyId="https://remote.example/@alice#main-key",signature="AAAA"`, "application/activity+json", http.StatusUnauthorized},

		// A browser sends no Signature, so it still gets the sign-in redirect. Must not regress.
		{"UnsignedBrowser", "", "text/html", http.StatusSeeOther},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {

			e := echo.New()
			request := httptest.NewRequest(http.MethodGet, "/@bob/pub/objects/123", nil)
			request.Host = "example.com" // Non-local host so we hit the plain (non-dump) response path

			if testCase.signature != "" {
				request.Header.Set("Signature", testCase.signature)
			}

			if testCase.accept != "" {
				request.Header.Set("Accept", testCase.accept)
			}

			recorder := httptest.NewRecorder()
			ctx := e.NewContext(request, recorder)

			errorHandler(derp.Unauthorized("test", "Invalid HTTP Signature"), ctx)

			require.Equal(t, testCase.expectCode, recorder.Code)
		})
	}
}

// TestRegisterWithHEAD_MirrorsEachGET pins that every GET route added inside registerWithHEAD gains
// a HEAD route with the same path, handler, and middleware, and that other methods do not.
func TestRegisterWithHEAD_MirrorsEachGET(t *testing.T) {

	// Register one GET route with its own middleware, and one POST route
	e := echo.New()
	middlewareRuns := 0

	countMiddleware := func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(ctx echo.Context) error {
			middlewareRuns++
			return next(ctx)
		}
	}

	registerWithHEAD(e, func() {
		e.GET("/api/v1/things/:id", func(ctx echo.Context) error { return ctx.String(http.StatusOK, "thing") }, countMiddleware)
		e.POST("/api/v1/things", func(ctx echo.Context) error { return ctx.NoContent(http.StatusCreated) })
	})

	// Only the GET route gains a HEAD
	methods := make(map[string]bool)

	for _, route := range e.Routes() {
		methods[route.Method+" "+route.Path] = true
	}

	require.True(t, methods["HEAD /api/v1/things/:id"])
	require.False(t, methods["HEAD /api/v1/things"], "only GET routes gain a HEAD")

	// The HEAD route answers through the GET route's own handler and middleware
	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, httptest.NewRequest(http.MethodHead, "/api/v1/things/42", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, 1, middlewareRuns)
}

// TestRegisterWithHEAD_RestoresTheHook pins that registerWithHEAD passes each route to a hook that was
// already installed, and puts that hook back when it finishes.
func TestRegisterWithHEAD_RestoresTheHook(t *testing.T) {

	e := echo.New()
	seen := make([]string, 0)

	e.OnAddRouteHandler = func(_ string, route echo.Route, _ echo.HandlerFunc, _ []echo.MiddlewareFunc) {
		seen = append(seen, route.Method+" "+route.Path)
	}

	registerWithHEAD(e, func() {
		e.GET("/api/v1/things", func(ctx echo.Context) error { return ctx.NoContent(http.StatusOK) })
	})

	require.NotNil(t, e.OnAddRouteHandler)
	require.Equal(t, []string{"GET /api/v1/things", "HEAD /api/v1/things"}, seen)
}

/******************************************
 * errorHandler
 ******************************************/

// hndHandleError runs errorHandler for one request and returns the recorded response
func hndHandleError(err error, method string, target string, host string, headers map[string]string) *httptest.ResponseRecorder {

	request := httptest.NewRequest(method, target, nil)
	request.Host = host

	for name, value := range headers {
		request.Header.Set(name, value)
	}

	recorder := httptest.NewRecorder()
	errorHandler(err, echo.New().NewContext(request, recorder))

	return recorder
}

// hndCaptureReports sends every derp.Report to the returned reporter until the test ends
func hndCaptureReports(t *testing.T) *capturingReporter {

	t.Helper()

	reporter := &capturingReporter{}
	derp.SetReporters(reporter)
	t.Cleanup(func() { derp.SetReporters(reporters.JSON{}) }) // derp's own init() default

	return reporter
}

// TestErrorHandler_Unauthorized pins where a signed-out caller is sent, by the kind of caller
func TestErrorHandler_Unauthorized(t *testing.T) {

	reporter := hndCaptureReports(t)
	unauthorized := derp.Unauthorized("test", "Sign in first")

	t.Run("a browser is redirected to the sign-in page, which returns it to where it was", func(t *testing.T) {
		recorder := hndHandleError(unauthorized, http.MethodGet, "/@me/settings?tab=profile&x=a%20b", "example.com", nil)

		require.Equal(t, http.StatusSeeOther, recorder.Code)
		require.Equal(t, "/signin?next=%2F%40me%2Fsettings%3Ftab%3Dprofile%26x%3Da%2520b", recorder.Header().Get(echo.HeaderLocation))
		require.Empty(t, recorder.Body.String())
	})

	t.Run("a browser on the sign-in page itself is not redirected again", func(t *testing.T) {
		recorder := hndHandleError(unauthorized, http.MethodPost, "/signin", "example.com", nil)

		require.Equal(t, http.StatusUnauthorized, recorder.Code)
		require.Empty(t, recorder.Header().Get(echo.HeaderLocation))
		require.Equal(t, "Sign in first", recorder.Body.String())
	})

	t.Run("a path under /signin is redirected like any other", func(t *testing.T) {
		recorder := hndHandleError(unauthorized, http.MethodGet, "/signin/reset", "example.com", nil)

		require.Equal(t, http.StatusSeeOther, recorder.Code)
		require.Equal(t, "/signin?next=%2Fsignin%2Freset", recorder.Header().Get(echo.HeaderLocation))
	})

	t.Run("an API client gets a JSON 401 with the message", func(t *testing.T) {
		recorder := hndHandleError(unauthorized, http.MethodGet, "/api/v1/accounts/verify_credentials", "example.com", nil)

		require.Equal(t, http.StatusUnauthorized, recorder.Code)
		require.Equal(t, "application/json", recorder.Header().Get(echo.HeaderContentType))
		require.Equal(t, "{\"error\":\"Sign in first\"}\n", recorder.Body.String())
	})

	t.Run("the path /api with no slash is not the API", func(t *testing.T) {
		recorder := hndHandleError(unauthorized, http.MethodGet, "/api", "example.com", nil)
		require.Equal(t, http.StatusSeeOther, recorder.Code)
	})

	t.Run("an ActivityPub client gets the status and message as JSON", func(t *testing.T) {
		recorder := hndHandleError(unauthorized, http.MethodGet, "/@bob", "example.com", map[string]string{"Accept": "application/activity+json"})

		require.Equal(t, http.StatusUnauthorized, recorder.Code)
		require.JSONEq(t, `{"statusCode":401,"message":"Sign in first"}`, recorder.Body.String())
	})

	t.Run("an ActivityPub client is answered as one even under /api/", func(t *testing.T) {
		recorder := hndHandleError(unauthorized, http.MethodGet, "/api/v1/x", "example.com", map[string]string{"Accept": "application/activity+json"})
		require.JSONEq(t, `{"statusCode":401,"message":"Sign in first"}`, recorder.Body.String())
	})

	t.Run("a local hostname changes nothing for a signed-out caller", func(t *testing.T) {
		recorder := hndHandleError(unauthorized, http.MethodGet, "/@me", "localhost", nil)
		require.Equal(t, http.StatusSeeOther, recorder.Code)
	})

	require.Empty(t, reporter.reported, "a signed-out caller is never reported")
}

// TestErrorHandler_CanceledRequest confirms that an error on a request the client abandoned writes and reports nothing
func TestErrorHandler_CanceledRequest(t *testing.T) {

	reporter := hndCaptureReports(t)

	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	request := httptest.NewRequest(http.MethodGet, "https://example.com/@bob", nil).WithContext(canceled)
	recorder := httptest.NewRecorder()
	ctx := echo.New().NewContext(request, recorder)

	errorHandler(derp.Internal("test", "Something broke"), ctx)

	require.False(t, ctx.Response().Committed)
	require.Empty(t, recorder.Body.String())
	require.Empty(t, reporter.reported)
}

// TestErrorHandler_ResponseFormats pins the body of a reported error for each kind of caller
func TestErrorHandler_ResponseFormats(t *testing.T) {

	reporter := hndCaptureReports(t)
	failure := derp.Internal("test", "Database exploded", "secret detail")
	missing := derp.NotFound("test", "No such thing")

	t.Run("a visitor to a public domain gets the status and its standard text", func(t *testing.T) {
		recorder := hndHandleError(failure, http.MethodGet, "/@bob", "example.com", nil)

		require.Equal(t, http.StatusInternalServerError, recorder.Code)
		require.Equal(t, "text/plain; charset=UTF-8", recorder.Header().Get(echo.HeaderContentType))
		require.Equal(t, "Internal Server Error", recorder.Body.String(), "a server failure's own message never reaches the visitor")
		require.NotContains(t, recorder.Body.String(), "secret detail")
	})

	t.Run("a developer on a local hostname gets the whole error as indented JSON", func(t *testing.T) {
		for _, host := range []string{"localhost", "localhost:8080", "127.0.0.1", "emissary.local"} {
			recorder := hndHandleError(failure, http.MethodGet, "/@bob", host, nil)

			require.Equal(t, http.StatusInternalServerError, recorder.Code, host)
			require.Equal(t, "application/json", recorder.Header().Get(echo.HeaderContentType), host)
			require.Contains(t, recorder.Body.String(), "\n  \"", host)
			require.Contains(t, recorder.Body.String(), "Database exploded", host)
			require.Contains(t, recorder.Body.String(), "secret detail", host)
		}
	})

	t.Run("an ActivityPub client on a public domain gets the status and message as JSON", func(t *testing.T) {
		recorder := hndHandleError(missing, http.MethodGet, "/@bob", "example.com", map[string]string{"Accept": "application/activity+json"})

		require.Equal(t, http.StatusNotFound, recorder.Code)
		require.JSONEq(t, `{"statusCode":404,"message":"No such thing"}`, recorder.Body.String())
	})

	t.Run("an API client gets the original message for a 4xx", func(t *testing.T) {
		recorder := hndHandleError(missing, http.MethodGet, "/api/v1/statuses/1", "example.com", nil)

		require.Equal(t, http.StatusNotFound, recorder.Code)
		require.Equal(t, "{\"error\":\"No such thing\"}\n", recorder.Body.String())
	})

	t.Run("an API client gets a generic message for a 5xx, on a local hostname too", func(t *testing.T) {
		for _, host := range []string{"example.com", "localhost"} {
			recorder := hndHandleError(failure, http.MethodPost, "/api/v1/statuses", host, nil)

			require.Equal(t, http.StatusInternalServerError, recorder.Code, host)
			require.Equal(t, "{\"error\":\"Internal Server Error\"}\n", recorder.Body.String(), host)
		}
	})

	t.Run("a plain Go error is a 500", func(t *testing.T) {
		recorder := hndHandleError(errors.New("plain failure"), http.MethodGet, "/@bob", "example.com", nil)
		require.Equal(t, http.StatusInternalServerError, recorder.Code)
	})

	// Every case above is reported once, with the request's address and method in its details
	require.NotEmpty(t, reporter.reported)

	for _, reported := range reporter.reported {
		require.Equal(t, "Generating web page", derp.Message(reported))
	}
}

// TestErrorHandler_ReportNamesTheRequest pins the details that ride along with a reported error
func TestErrorHandler_ReportNamesTheRequest(t *testing.T) {

	reporter := hndCaptureReports(t)

	hndHandleError(derp.Internal("test", "Database exploded"), http.MethodPatch, "/@bob/edit?x=1", "example.com", nil)

	require.Len(t, reporter.reported, 1)

	encoded, err := json.Marshal(reporter.reported[0])
	require.NoError(t, err)
	require.Contains(t, string(encoded), "url: https://example.com/@bob/edit?x=REDACTED", "a query value may be a secret")
	require.Contains(t, string(encoded), "method: PATCH")
}

// TestErrorHandler_CommittedResponse confirms that an error arriving after the response was sent adds nothing to it
func TestErrorHandler_CommittedResponse(t *testing.T) {

	reporter := hndCaptureReports(t)

	request := httptest.NewRequest(http.MethodGet, "https://example.com/@bob", nil)
	recorder := httptest.NewRecorder()
	ctx := echo.New().NewContext(request, recorder)
	require.NoError(t, ctx.String(http.StatusOK, "already sent"))

	errorHandler(derp.Internal("test", "Too late"), ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "already sent", recorder.Body.String())
	require.Empty(t, reporter.reported, "the late error is dropped, not reported")
}

// TestAPIErrorMessage_Boundaries pins which codes show their own message and which show the generic one
func TestAPIErrorMessage_Boundaries(t *testing.T) {

	// check builds an error with one code and compares the text an API client is shown
	check := func(code int, expected string) {
		t.Helper()
		err := derp.Wrap(derp.Internal("inner", "Root message", derp.WithCode(code)), "outer", "Wrapper message")
		require.Equal(t, expected, apiErrorMessage(err), "code %d", code)
	}

	check(http.StatusBadRequest, "Root message")
	check(http.StatusUnprocessableEntity, "Root message")
	check(499, "Root message")
	check(http.StatusInternalServerError, "Internal Server Error")
	check(http.StatusBadGateway, "Internal Server Error")
	check(599, "Internal Server Error")
	check(0, "Root message")
	check(-1, "Root message")

	// A plain Go error has no code, which derp reads as a 500
	require.Equal(t, "Internal Server Error", apiErrorMessage(errors.New("plain failure")))
	require.Equal(t, "", apiErrorMessage(nil), "a nil error has code zero and no message")
}

// TestHandleActivityPubError pins which requests are answered as ActivityPub, and with what
func TestHandleActivityPubError(t *testing.T) {

	// check asks whether one Accept header is answered here
	check := func(name string, accept string, expectHandled bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "https://example.com/@bob", nil)

			if accept != "" {
				request.Header.Set("Accept", accept)
			}

			recorder := httptest.NewRecorder()
			handled := handleActivityPubError(echo.New().NewContext(request, recorder), derp.Forbidden("test", "Not for you"))

			require.Equal(t, expectHandled, handled)

			if !expectHandled {
				require.Empty(t, recorder.Body.String())
				return
			}

			require.Equal(t, http.StatusForbidden, recorder.Code)
			require.JSONEq(t, `{"statusCode":403,"message":"Not for you"}`, recorder.Body.String())
		})
	}

	check("no Accept header", "", false)
	check("a browser", "text/html,application/xhtml+xml", false)
	check("plain JSON counts as ActivityPub", "application/json", true)
	check("any type at all does not", "*/*", false)
	check("activity+json", "application/activity+json", true)
	check("ld+json with the ActivityStreams profile", `application/ld+json; profile="https://www.w3.org/ns/activitystreams"`, true)
}

// TestRefuseHead_Bytes pins the 405 and the Allow header that a route refusing HEAD answers with
func TestRefuseHead_Bytes(t *testing.T) {

	recorder := httptest.NewRecorder()
	ctx := echo.New().NewContext(httptest.NewRequest(http.MethodHead, "/oauth/clients/x/callback", nil), recorder)

	require.Equal(t, echo.ErrMethodNotAllowed, refuseHead(ctx))
	require.Equal(t, "OPTIONS, GET", recorder.Header().Get(echo.HeaderAllow))
	require.False(t, ctx.Response().Committed, "the status is written by the error handler")
}

// TestRegisterWithHEAD_NoRoutes confirms that a registration that adds nothing leaves the router as it was
func TestRegisterWithHEAD_NoRoutes(t *testing.T) {

	e := echo.New()
	calls := 0

	registerWithHEAD(e, func() { calls++ })

	require.Equal(t, 1, calls)
	require.Empty(t, e.Routes())
	require.Nil(t, e.OnAddRouteHandler)
}

// FuzzErrorHandler confirms that any path, host, and error code is answered once, with that code or a redirect
func FuzzErrorHandler(f *testing.F) {

	f.Add("/@bob", "example.com", "", 500)
	f.Add("/api/v1/x", "example.com", "", 401)
	f.Add("/signin", "example.com", "", 401)
	f.Add("/@bob", "localhost", "application/activity+json", 404)
	f.Add("/a b?x=%zz", "\xff", "\x00", 0)
	f.Add("/", "", "text/html", 302)

	derp.SetReporters(&capturingReporter{})
	f.Cleanup(func() { derp.SetReporters(reporters.JSON{}) })

	f.Fuzz(func(t *testing.T, path string, host string, accept string, code int) {

		// RULE: Only codes that net/http can write, and paths that parse, reach a real handler
		if (code < 100) || (code > 599) {
			t.Skip()
		}

		target, err := url.Parse("https://example.com/")
		require.NoError(t, err)
		target.Path = "/" + path

		request, err := http.NewRequest(http.MethodGet, target.String(), nil)

		if err != nil {
			t.Skip()
		}

		request.Host = host
		request.Header.Set("Accept", accept)

		recorder := httptest.NewRecorder()
		errorHandler(derp.Internal("fuzz", "Fuzzed failure", derp.WithCode(code)), echo.New().NewContext(request, recorder))

		if (code == http.StatusUnauthorized) && (recorder.Code == http.StatusSeeOther) {
			require.True(t, strings.HasPrefix(recorder.Header().Get(echo.HeaderLocation), "/signin?next="))
			return
		}

		require.Equal(t, code, recorder.Code)
	})
}

/******************************************
 * Startup Without a Port
 ******************************************/

// hndConfigProvider is a server.ConfigProvider that returns one fixed configuration
type hndConfigProvider struct {
	config config.Config
}

// Config implements server.ConfigProvider
func (provider hndConfigProvider) Config() config.Config { return provider.config }

// hndCaptureStdout runs action and returns everything it printed to standard output
func hndCaptureStdout(t *testing.T, action func()) string {

	t.Helper()

	reader, writer, err := os.Pipe()
	require.NoError(t, err)

	original := os.Stdout
	os.Stdout = writer

	action()

	os.Stdout = original
	require.NoError(t, writer.Close())

	output, err := io.ReadAll(reader)
	require.NoError(t, err)

	return string(output)
}

// TestStartHTTP_NoPort confirms that a configuration with no HTTP port starts nothing and says so
func TestStartHTTP_NoPort(t *testing.T) {

	e := echo.New()

	output := hndCaptureStdout(t, func() {
		startHTTP(hndConfigProvider{}, e)
	})

	require.Equal(t, "NO HTTP PORT CONFIGURED. Skipping HTTP server\n", output)
	require.Nil(t, e.Listener, "no port was bound")

	// NOT COVERED: the branch that binds the port. Its loop never returns, and it holds a real port.
}

// TestStartHTTPS_NoPort confirms that a configuration with no HTTPS port starts nothing and says so
func TestStartHTTPS_NoPort(t *testing.T) {

	e := echo.New()

	output := hndCaptureStdout(t, func() {
		startHTTPS(hndConfigProvider{}, e)
	})

	require.Equal(t, "NO HTTPS PORT CONFIGURED. Skipping HTTPS server.\n", output)
	require.Nil(t, e.TLSListener)
	require.Nil(t, e.AutoTLSManager.HostPolicy, "no certificate manager was built")
}

// TestStartHTTPS_NoPublicDomain confirms that HTTPS is skipped while every configured domain is local
func TestStartHTTPS_NoPublicDomain(t *testing.T) {

	const skipped = "Skipping HTTPS server because there are no non-local domains.\nAdd a non-local domain and restart the server to enable HTTPS.\n"

	// check starts HTTPS for one set of hostnames, none of which may reach the public internet
	check := func(name string, hostnames ...string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			provider := hndConfigProvider{config: config.NewConfig()}
			provider.config.HTTPSPort = 8443

			for _, hostname := range hostnames {
				provider.config.Domains.Put(config.Domain{DomainID: hostname, Hostname: hostname})
			}

			e := echo.New()
			output := hndCaptureStdout(t, func() { startHTTPS(provider, e) })

			require.Equal(t, skipped, output)
			require.Nil(t, e.TLSListener)
			require.Nil(t, e.AutoTLSManager.HostPolicy)
		})
	}

	check("no domains at all")
	check("localhost alone", "localhost")
	check("several local names", "localhost", "emissary.local", "127.0.0.1")

	// NOT COVERED: a configuration with a public domain. It builds the certificate manager and
	// then binds the TLS port in a loop that never returns.
}

// TestStartHTTP_OptionsOverrideTheConfig confirms that a config option is applied to a copy before the port is read
func TestStartHTTP_OptionsOverrideTheConfig(t *testing.T) {

	provider := hndConfigProvider{config: config.NewConfig()}
	provider.config.HTTPPort = 8080

	// The option clears the port, so nothing is bound and the provider's own copy is untouched
	clearPort := func(value *config.Config) { value.HTTPPort = 0 }

	output := hndCaptureStdout(t, func() {
		startHTTP(provider, echo.New(), clearPort)
	})

	require.Equal(t, "NO HTTP PORT CONFIGURED. Skipping HTTP server\n", output)
	require.Equal(t, 8080, provider.config.HTTPPort)
}

// TestGracefulShutdown_ServerNeverStarted confirms that shutting down an idle Echo instance returns at once
func TestGracefulShutdown_ServerNeverStarted(t *testing.T) {

	e := echo.New()
	started := time.Now()

	gracefulShutdown(e)

	require.Less(t, time.Since(started), 4*time.Second, "an idle server does not wait out the five-second limit")

	// NOT COVERED: a shutdown that fails calls e.Logger.Fatal, which ends the process.
}

// NOT COVERED: main and openLocalhostBrowser. main reads the command line, loads a configuration,
// binds ports, and blocks on SIGINT; openLocalhostBrowser opens a real browser window, and calls
// os.Exit when no port is configured.

/******************************************
 * Route Registration
 ******************************************/

// hndRouteTable returns every method and path registered on an Echo instance, sorted
func hndRouteTable(e *echo.Echo) []string {

	result := make([]string, 0, len(e.Routes()))

	for _, route := range e.Routes() {
		result = append(result, route.Method+" "+route.Path)
	}

	sort.Strings(result)
	return result
}

// TestMakeApplicationRoutes_RouteTable pins every method and path that the live server answers
func TestMakeApplicationRoutes_RouteTable(t *testing.T) {

	expected := hndApplicationRoutes()
	actual := hndRouteTable(makeTestRoutes())

	// Report the differences by name before the whole-table comparison, which is hard to read
	require.Empty(t, hndMissing(expected, actual), "routes that are no longer registered")
	require.Empty(t, hndMissing(actual, expected), "routes that this table does not list")
	require.Equal(t, expected, actual)
}

// hndMissing returns each value of the first list that the second does not hold
func hndMissing(first []string, second []string) []string {

	held := make(map[string]bool, len(second))

	for _, value := range second {
		held[value] = true
	}

	result := make([]string, 0)

	for _, value := range first {
		if !held[value] {
			result = append(result, value)
		}
	}

	return result
}

// TestMakeApplicationRoutes_NoDuplicates confirms that no method and path is registered twice
func TestMakeApplicationRoutes_NoDuplicates(t *testing.T) {

	seen := map[string]bool{}

	for _, route := range hndRouteTable(makeTestRoutes()) {
		require.False(t, seen[route], "route %q is registered twice", route)
		seen[route] = true
	}
}

// TestMakeApplicationRoutes_Methods confirms that only these seven methods are ever registered
func TestMakeApplicationRoutes_Methods(t *testing.T) {

	counts := map[string]int{}

	for _, route := range makeTestRoutes().Routes() {
		counts[route.Method]++
	}

	// TRACE, CONNECT and OPTIONS have no routes; echo answers OPTIONS and refuses the others
	methods := make([]string, 0, len(counts))

	for method := range counts {
		methods = append(methods, method)
	}

	sort.Strings(methods)
	require.Equal(t, []string{"DELETE", "GET", "HEAD", "PATCH", "POST", "PUT", "QUERY"}, methods)
	require.Equal(t, counts["GET"], counts["HEAD"], "every GET has a HEAD beside it")
}

// TestMakeStandardRoutes_RegistersTheSameTable confirms that the live server's routes are the application routes
func TestMakeStandardRoutes_RegistersTheSameTable(t *testing.T) {

	// A zero Factory is enough to register: its firewall is nil, and no request is served here
	e := echo.New()

	output := hndCaptureStdout(t, func() {
		makeStandardRoutes(&server.Factory{}, e)
	})

	require.Equal(t, "Starting Emissary Server.\n", output)
	require.Equal(t, hndApplicationRoutes(), hndRouteTable(e))

	// NOT COVERED: a request through the middleware stack. The firewall needs a live Factory.
}

// hndSetupStorage is a config.Storage that holds nothing and publishes nothing
type hndSetupStorage struct{}

// Subscribe implements config.Storage; no update is ever published
func (hndSetupStorage) Subscribe() <-chan config.Config { return nil }

// Read implements config.Storage, returning an empty configuration
func (hndSetupStorage) Read() (config.Config, error) { return config.NewConfig(), nil }

// Write implements config.Storage, returning the value unchanged
func (hndSetupStorage) Write(value config.Config) (config.Config, error) { return value, nil }

// Close implements config.Storage
func (hndSetupStorage) Close() {}

// hndNewSetupEcho returns an Echo instance that serves the setup console for an empty configuration
func hndNewSetupEcho(t *testing.T) *echo.Echo {

	t.Helper()

	// The setup factory replaces derp's reporters and the log level, so both are put back
	logLevel := zerolog.GlobalLevel()

	t.Cleanup(func() {
		zerolog.SetGlobalLevel(logLevel)
		derp.SetReporters(reporters.JSON{})
	})

	// Every folder is a temporary directory, and there is no database
	folder := func() mapof.String {
		return mapof.String{"adapter": config.FolderAdapterFile, "location": t.TempDir()}
	}

	firstConfig := config.NewConfig()
	firstConfig.AttachmentOriginals = folder()
	firstConfig.AttachmentCache = folder()
	firstConfig.ExportCache = folder()

	// A closed subscription ends the factory's update loop at once
	subscription := make(chan config.Config)
	close(subscription)

	factory := server.NewSetupFactory(hndSetupStorage{}, firstConfig, subscription, embeddedFiles)

	e := echo.New()
	e.HTTPErrorHandler = errorHandler

	output := hndCaptureStdout(t, func() { makeSetupRoutes(factory, e) })
	require.Equal(t, "Starting Emissary Setup Console.\n", output)

	return e
}

// TestMakeSetupRoutes_RouteTable pins every method and path that the setup console answers
func TestMakeSetupRoutes_RouteTable(t *testing.T) {

	e := hndNewSetupEcho(t)

	require.Equal(t, []string{
		"DELETE /domains/:domain",
		"DELETE /domains/:domain/users/:user",
		"GET /",
		"GET /.themes/:themeId/:bundleId",
		"GET /.themes/:themeId/resources/:filename",
		"GET /domains",
		"GET /domains/:domain",
		"GET /domains/:domain/users",
		"GET /server",
		"GET /server/:section",
		"POST /domains/:domain",
		"POST /domains/:domain/users",
		"POST /domains/:domain/users/:user/invite",
		"POST /server",
		"POST /server/:section",
	}, hndRouteTable(e))
}

// TestMakeSetupRoutes_OnlyLocalhostIsServed confirms that the console answers its own machine and no one else
func TestMakeSetupRoutes_OnlyLocalhostIsServed(t *testing.T) {

	e := hndNewSetupEcho(t)

	// request asks the console for its front page under one Host header
	request := func(host string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.Host = host
		request.RemoteAddr = "127.0.0.1:4000"
		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, request)
		return recorder
	}

	local := request("localhost")
	require.Equal(t, http.StatusOK, local.Code)
	require.Contains(t, local.Header().Get(echo.HeaderContentType), "text/html")
	require.Contains(t, local.Body.String(), "<html")

	for _, host := range []string{"example.com", "localhost.evil.example", "evil.example:80", ""} {
		refused := request(host)
		require.NotEqual(t, http.StatusOK, refused.Code, "host %q", host)
		require.NotContains(t, refused.Body.String(), "<html", "host %q", host)
	}
}

// TestMakeSetupRoutes_RefusesCrossOriginPosts confirms that another website cannot post to the console
func TestMakeSetupRoutes_RefusesCrossOriginPosts(t *testing.T) {

	e := hndNewSetupEcho(t)

	request := httptest.NewRequest(http.MethodPost, "/server", strings.NewReader("adminEmail=mallory%40evil.example"))
	request.Host = "localhost"
	request.RemoteAddr = "127.0.0.1:4000"
	request.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	request.Header.Set("Origin", "https://evil.example")
	request.Header.Set("Sec-Fetch-Site", "cross-site")

	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusForbidden, recorder.Code)
}

/******************************************
 * Route Tables
 ******************************************/

// hndApplicationRoutes lists every method and path that makeApplicationRoutes registers, sorted
func hndApplicationRoutes() []string {
	return []string{
		"DELETE /:stream",
		"DELETE /@me/push-subscriptions",
		"DELETE /api/**",
		"DELETE /api/v1/announcements/:id/reactions/:name",
		"DELETE /api/v1/conversations/:id",
		"DELETE /api/v1/domain_blocks",
		"DELETE /api/v1/featured_tags/:id",
		"DELETE /api/v1/filters/:id",
		"DELETE /api/v1/lists/:id",
		"DELETE /api/v1/lists/:id/accounts",
		"DELETE /api/v1/profile/avatar",
		"DELETE /api/v1/profile/header",
		"DELETE /api/v1/push/subscription",
		"DELETE /api/v1/scheduled_statuses/:id",
		"DELETE /api/v1/statuses/:id",
		"DELETE /api/v1/suggestions/:account_id",
		"DELETE /api/v2/filters/:id",
		"DELETE /api/v2/filters/keywords/:id",
		"DELETE /api/v2/filters/statuses/:id",
		"GET /",
		"GET /.api/actors",
		"GET /.api/collectionHeader",
		"GET /.checkout",
		"GET /.checkout/response",
		"GET /.domain/attachments/:attachmentId",
		"GET /.echo",
		"GET /.geocode/autocomplete",
		"GET /.geocode/network",
		"GET /.giphy",
		"GET /.imported",
		"GET /.intents/:intent",
		"GET /.intents/discover",
		"GET /.mailchimp/webhook/:userConnectionId",
		"GET /.oembed",
		"GET /.ostatus/tunnel",
		"GET /.searchTag/:searchTagId/attachments/:attachmentId",
		"GET /.sso",
		"GET /.stripe-connect/connect",
		"GET /.stripe-connect/return",
		"GET /.templates/:templateId/:bundleId",
		"GET /.templates/:templateId/resources/:filename",
		"GET /.themes/:themeId/:bundleId",
		"GET /.themes/:themeId/resources/:filename",
		"GET /.unsplash/collections/:collection/random",
		"GET /.unsplash/photos/:photo",
		"GET /.validate/circle/name",
		"GET /.validate/folder/name",
		"GET /.validate/group/token",
		"GET /.validate/signupCode",
		"GET /.validate/stream/token",
		"GET /.validate/user/exists",
		"GET /.validate/user/username",
		"GET /.web-push-worker.js",
		"GET /.well-known/atproto-did",
		"GET /.well-known/change-password",
		"GET /.well-known/host-meta",
		"GET /.well-known/host-meta.json",
		"GET /.well-known/nodeinfo",
		"GET /.well-known/nodeinfo/2.0",
		"GET /.well-known/nodeinfo/2.1",
		"GET /.well-known/oauth-authorization-server",
		"GET /.well-known/openid-configuration",
		"GET /.well-known/security.txt",
		"GET /.well-known/webfinger",
		"GET /.well-known/x-nodeinfo2",
		"GET /.widgets/:widgetId/:bundleId",
		"GET /.widgets/:widgetId/resources/:filename",
		"GET /:objectId/sse/import-progress",
		"GET /:stream",
		"GET /:stream/:action",
		"GET /:stream/attachments/:attachmentId",
		"GET /:stream/pub",
		"GET /:stream/pub/children",
		"GET /:stream/pub/dislikes",
		"GET /:stream/pub/followers",
		"GET /:stream/pub/likes",
		"GET /:stream/pub/outbox",
		"GET /:stream/pub/outbox/:messageId",
		"GET /:stream/pub/quoteAuthorization/:quoteAuthorizationId",
		"GET /:stream/pub/replies",
		"GET /:stream/pub/shares",
		"GET /:stream/qrcode",
		"GET /:stream/sse",
		"GET /:stream/sse/child-updated",
		"GET /:stream/sse/new-replies",
		"GET /:stream/sse/stream-source-updated",
		"GET /:stream/sse/updated",
		"GET /@:userId",
		"GET /@:userId/:action",
		"GET /@:userId/attachments/:attachmentId",
		"GET /@:userId/export",
		"GET /@:userId/export/:collection",
		"GET /@:userId/export/:collection/:recordId",
		"GET /@:userId/export/complete",
		"GET /@:userId/export/emissary-stream/:streamId/attachments",
		"GET /@:userId/export/emissary-stream/:streamId/attachments/:attachmentId",
		"GET /@:userId/export/emissary-stream/:streamId/attachments/:attachmentId/original",
		"GET /@:userId/pub",
		"GET /@:userId/pub/circles/:circleId",
		"GET /@:userId/pub/collections/:collectionId",
		"GET /@:userId/pub/featured",
		"GET /@:userId/pub/followers",
		"GET /@:userId/pub/following",
		"GET /@:userId/pub/following/:followingId",
		"GET /@:userId/pub/inbox",
		"GET /@:userId/pub/inbox/direct-messages",
		"GET /@:userId/pub/inbox/direct-messages/mls",
		"GET /@:userId/pub/keyPackages",
		"GET /@:userId/pub/keyPackages/:keyPackageId",
		"GET /@:userId/pub/objects",
		"GET /@:userId/pub/objects/:objectId",
		"GET /@:userId/pub/outbox",
		"GET /@:userId/pub/outbox/:messageId",
		"GET /@:userId/qrcode",
		"GET /@:userId/sse",
		"GET /@application",
		"GET /@application/followers",
		"GET /@application/following",
		"GET /@application/inbox",
		"GET /@application/liked",
		"GET /@application/outbox",
		"GET /@guest",
		"GET /@guest/:action",
		"GET /@guest/delete/:privilegeId",
		"GET /@guest/signin",
		"GET /@guest/signin/jwt",
		"GET /@me",
		"GET /@me/conversations",
		"GET /@me/conversations/:action",
		"GET /@me/intent/announce",
		"GET /@me/intent/continue",
		"GET /@me/intent/create",
		"GET /@me/intent/dislike",
		"GET /@me/intent/follow",
		"GET /@me/intent/like",
		"GET /@me/newsfeed",
		"GET /@me/newsfeed/:action",
		"GET /@me/notifications",
		"GET /@me/notifications/:action",
		"GET /@me/outbox",
		"GET /@me/settings",
		"GET /@me/settings/:action",
		"GET /@me/sse",
		"GET /@me/sse/following-updated",
		"GET /@me/sse/inbox",
		"GET /@me/sse/inbox/direct-messages",
		"GET /@me/sse/inbox/direct-messages/mls",
		"GET /@me/sse/notifications",
		"GET /@me/sse/updated",
		"GET /@me/welcome",
		"GET /@search",
		"GET /@search/pub/followers",
		"GET /@search/pub/following",
		"GET /@search/pub/inbox",
		"GET /@search/pub/outbox",
		"GET /@search/pub/outbox/:searchResultId",
		"GET /@search_:searchId",
		"GET /@search_:searchId/pub/followers",
		"GET /@search_:searchId/pub/following",
		"GET /@search_:searchId/pub/inbox",
		"GET /@search_:searchId/pub/outbox",
		"GET /@search_:searchId/pub/outbox/:searchResultId",
		"GET /@service",
		"GET /@service/followers",
		"GET /@service/following",
		"GET /@service/inbox",
		"GET /@service/liked",
		"GET /@service/outbox",
		"GET /admin",
		"GET /admin/:param1",
		"GET /admin/:param1/:param2",
		"GET /admin/:param1/:param2/:param3",
		"GET /ads.txt",
		"GET /api/**",
		"GET /api/oembed",
		"GET /api/v1/accounts",
		"GET /api/v1/accounts/:account_id/collections",
		"GET /api/v1/accounts/:id",
		"GET /api/v1/accounts/:id/endorsements",
		"GET /api/v1/accounts/:id/featured_tags",
		"GET /api/v1/accounts/:id/followers",
		"GET /api/v1/accounts/:id/following",
		"GET /api/v1/accounts/:id/lists",
		"GET /api/v1/accounts/:id/statuses",
		"GET /api/v1/accounts/familiar_followers",
		"GET /api/v1/accounts/lookup",
		"GET /api/v1/accounts/relationships",
		"GET /api/v1/accounts/search",
		"GET /api/v1/accounts/verify_credentials",
		"GET /api/v1/announcements",
		"GET /api/v1/apps/verify_credentials",
		"GET /api/v1/blocks",
		"GET /api/v1/bookmarks",
		"GET /api/v1/conversations",
		"GET /api/v1/custom_emojis",
		"GET /api/v1/directory",
		"GET /api/v1/domain_blocks",
		"GET /api/v1/endorsements",
		"GET /api/v1/favourites",
		"GET /api/v1/featured_tags",
		"GET /api/v1/featured_tags/suggestions",
		"GET /api/v1/filters",
		"GET /api/v1/filters/:id",
		"GET /api/v1/follow_requests",
		"GET /api/v1/followed_tags",
		"GET /api/v1/instance",
		"GET /api/v1/instance/activity",
		"GET /api/v1/instance/domain_blocks",
		"GET /api/v1/instance/extended_description",
		"GET /api/v1/instance/peers",
		"GET /api/v1/instance/rules",
		"GET /api/v1/instance/translation_languages",
		"GET /api/v1/lists",
		"GET /api/v1/lists/:id",
		"GET /api/v1/lists/:id/accounts",
		"GET /api/v1/markers",
		"GET /api/v1/media/:id",
		"GET /api/v1/mutes",
		"GET /api/v1/notifications",
		"GET /api/v1/notifications/:id",
		"GET /api/v1/notifications/requests",
		"GET /api/v1/notifications/unread_count",
		"GET /api/v1/polls/:id",
		"GET /api/v1/preferences",
		"GET /api/v1/push/subscription",
		"GET /api/v1/scheduled_statuses",
		"GET /api/v1/scheduled_statuses/:id",
		"GET /api/v1/statuses/:id",
		"GET /api/v1/statuses/:id/context",
		"GET /api/v1/statuses/:id/favourited_by",
		"GET /api/v1/statuses/:id/history",
		"GET /api/v1/statuses/:id/reblogged_by",
		"GET /api/v1/statuses/:id/source",
		"GET /api/v1/streaming",
		"GET /api/v1/streaming/health",
		"GET /api/v1/suggestions",
		"GET /api/v1/tags/:id",
		"GET /api/v1/timelines/home",
		"GET /api/v1/timelines/list/:list_id",
		"GET /api/v1/timelines/public",
		"GET /api/v1/timelines/tag/:hashtag",
		"GET /api/v1/trends",
		"GET /api/v1/trends/links",
		"GET /api/v1/trends/statuses",
		"GET /api/v1/trends/tags",
		"GET /api/v2/filters",
		"GET /api/v2/filters/:filter_id/keywords",
		"GET /api/v2/filters/:filter_id/statuses",
		"GET /api/v2/filters/:id",
		"GET /api/v2/filters/keywords/:id",
		"GET /api/v2/filters/statuses/:id",
		"GET /api/v2/instance",
		"GET /api/v2/notifications/policy",
		"GET /api/v2/search",
		"GET /api/v2/suggestions",
		"GET /apple-touch-icon-precomposed.png",
		"GET /apple-touch-icon.png",
		"GET /favicon.ico",
		"GET /favicon.png",
		"GET /humans.txt",
		"GET /manifest.json",
		"GET /nodeinfo/2.0",
		"GET /nodeinfo/2.0.json",
		"GET /nodeinfo/2.1",
		"GET /nodeinfo/2.1.json",
		"GET /oauth/authorize",
		"GET /oauth/clients/:provider",
		"GET /oauth/clients/:provider/callback",
		"GET /oauth/clients/import/callback",
		"GET /oauth/clients/redirect",
		"GET /oauth/metadata",
		"GET /poco",
		"GET /register",
		"GET /register/:action",
		"GET /register/complete",
		"GET /robots.txt",
		"GET /security.txt",
		"GET /signin",
		"GET /signin/reset",
		"GET /signin/reset-code",
		"GET /signin/verify-email",
		"GET /signin/verify-email/:jwt",
		"GET /signout",
		"GET /sitemap.xml",
		"GET /startup",
		"GET /startup/:action",
		"HEAD /",
		"HEAD /.api/actors",
		"HEAD /.api/collectionHeader",
		"HEAD /.checkout",
		"HEAD /.checkout/response",
		"HEAD /.domain/attachments/:attachmentId",
		"HEAD /.echo",
		"HEAD /.geocode/autocomplete",
		"HEAD /.geocode/network",
		"HEAD /.giphy",
		"HEAD /.imported",
		"HEAD /.intents/:intent",
		"HEAD /.intents/discover",
		"HEAD /.mailchimp/webhook/:userConnectionId",
		"HEAD /.oembed",
		"HEAD /.ostatus/tunnel",
		"HEAD /.searchTag/:searchTagId/attachments/:attachmentId",
		"HEAD /.sso",
		"HEAD /.stripe-connect/connect",
		"HEAD /.stripe-connect/return",
		"HEAD /.templates/:templateId/:bundleId",
		"HEAD /.templates/:templateId/resources/:filename",
		"HEAD /.themes/:themeId/:bundleId",
		"HEAD /.themes/:themeId/resources/:filename",
		"HEAD /.unsplash/collections/:collection/random",
		"HEAD /.unsplash/photos/:photo",
		"HEAD /.validate/circle/name",
		"HEAD /.validate/folder/name",
		"HEAD /.validate/group/token",
		"HEAD /.validate/signupCode",
		"HEAD /.validate/stream/token",
		"HEAD /.validate/user/exists",
		"HEAD /.validate/user/username",
		"HEAD /.web-push-worker.js",
		"HEAD /.well-known/atproto-did",
		"HEAD /.well-known/change-password",
		"HEAD /.well-known/host-meta",
		"HEAD /.well-known/host-meta.json",
		"HEAD /.well-known/nodeinfo",
		"HEAD /.well-known/nodeinfo/2.0",
		"HEAD /.well-known/nodeinfo/2.1",
		"HEAD /.well-known/oauth-authorization-server",
		"HEAD /.well-known/openid-configuration",
		"HEAD /.well-known/security.txt",
		"HEAD /.well-known/webfinger",
		"HEAD /.well-known/x-nodeinfo2",
		"HEAD /.widgets/:widgetId/:bundleId",
		"HEAD /.widgets/:widgetId/resources/:filename",
		"HEAD /:objectId/sse/import-progress",
		"HEAD /:stream",
		"HEAD /:stream/:action",
		"HEAD /:stream/attachments/:attachmentId",
		"HEAD /:stream/pub",
		"HEAD /:stream/pub/children",
		"HEAD /:stream/pub/dislikes",
		"HEAD /:stream/pub/followers",
		"HEAD /:stream/pub/likes",
		"HEAD /:stream/pub/outbox",
		"HEAD /:stream/pub/outbox/:messageId",
		"HEAD /:stream/pub/quoteAuthorization/:quoteAuthorizationId",
		"HEAD /:stream/pub/replies",
		"HEAD /:stream/pub/shares",
		"HEAD /:stream/qrcode",
		"HEAD /:stream/sse",
		"HEAD /:stream/sse/child-updated",
		"HEAD /:stream/sse/new-replies",
		"HEAD /:stream/sse/stream-source-updated",
		"HEAD /:stream/sse/updated",
		"HEAD /@:userId",
		"HEAD /@:userId/:action",
		"HEAD /@:userId/attachments/:attachmentId",
		"HEAD /@:userId/export",
		"HEAD /@:userId/export/:collection",
		"HEAD /@:userId/export/:collection/:recordId",
		"HEAD /@:userId/export/complete",
		"HEAD /@:userId/export/emissary-stream/:streamId/attachments",
		"HEAD /@:userId/export/emissary-stream/:streamId/attachments/:attachmentId",
		"HEAD /@:userId/export/emissary-stream/:streamId/attachments/:attachmentId/original",
		"HEAD /@:userId/pub",
		"HEAD /@:userId/pub/circles/:circleId",
		"HEAD /@:userId/pub/collections/:collectionId",
		"HEAD /@:userId/pub/featured",
		"HEAD /@:userId/pub/followers",
		"HEAD /@:userId/pub/following",
		"HEAD /@:userId/pub/following/:followingId",
		"HEAD /@:userId/pub/inbox",
		"HEAD /@:userId/pub/inbox/direct-messages",
		"HEAD /@:userId/pub/inbox/direct-messages/mls",
		"HEAD /@:userId/pub/keyPackages",
		"HEAD /@:userId/pub/keyPackages/:keyPackageId",
		"HEAD /@:userId/pub/objects",
		"HEAD /@:userId/pub/objects/:objectId",
		"HEAD /@:userId/pub/outbox",
		"HEAD /@:userId/pub/outbox/:messageId",
		"HEAD /@:userId/qrcode",
		"HEAD /@:userId/sse",
		"HEAD /@application",
		"HEAD /@application/followers",
		"HEAD /@application/following",
		"HEAD /@application/inbox",
		"HEAD /@application/liked",
		"HEAD /@application/outbox",
		"HEAD /@guest",
		"HEAD /@guest/:action",
		"HEAD /@guest/delete/:privilegeId",
		"HEAD /@guest/signin",
		"HEAD /@guest/signin/jwt",
		"HEAD /@me",
		"HEAD /@me/conversations",
		"HEAD /@me/conversations/:action",
		"HEAD /@me/intent/announce",
		"HEAD /@me/intent/continue",
		"HEAD /@me/intent/create",
		"HEAD /@me/intent/dislike",
		"HEAD /@me/intent/follow",
		"HEAD /@me/intent/like",
		"HEAD /@me/newsfeed",
		"HEAD /@me/newsfeed/:action",
		"HEAD /@me/notifications",
		"HEAD /@me/notifications/:action",
		"HEAD /@me/outbox",
		"HEAD /@me/settings",
		"HEAD /@me/settings/:action",
		"HEAD /@me/sse",
		"HEAD /@me/sse/following-updated",
		"HEAD /@me/sse/inbox",
		"HEAD /@me/sse/inbox/direct-messages",
		"HEAD /@me/sse/inbox/direct-messages/mls",
		"HEAD /@me/sse/notifications",
		"HEAD /@me/sse/updated",
		"HEAD /@me/welcome",
		"HEAD /@search",
		"HEAD /@search/pub/followers",
		"HEAD /@search/pub/following",
		"HEAD /@search/pub/inbox",
		"HEAD /@search/pub/outbox",
		"HEAD /@search/pub/outbox/:searchResultId",
		"HEAD /@search_:searchId",
		"HEAD /@search_:searchId/pub/followers",
		"HEAD /@search_:searchId/pub/following",
		"HEAD /@search_:searchId/pub/inbox",
		"HEAD /@search_:searchId/pub/outbox",
		"HEAD /@search_:searchId/pub/outbox/:searchResultId",
		"HEAD /@service",
		"HEAD /@service/followers",
		"HEAD /@service/following",
		"HEAD /@service/inbox",
		"HEAD /@service/liked",
		"HEAD /@service/outbox",
		"HEAD /admin",
		"HEAD /admin/:param1",
		"HEAD /admin/:param1/:param2",
		"HEAD /admin/:param1/:param2/:param3",
		"HEAD /ads.txt",
		"HEAD /api/**",
		"HEAD /api/oembed",
		"HEAD /api/v1/accounts",
		"HEAD /api/v1/accounts/:account_id/collections",
		"HEAD /api/v1/accounts/:id",
		"HEAD /api/v1/accounts/:id/endorsements",
		"HEAD /api/v1/accounts/:id/featured_tags",
		"HEAD /api/v1/accounts/:id/followers",
		"HEAD /api/v1/accounts/:id/following",
		"HEAD /api/v1/accounts/:id/lists",
		"HEAD /api/v1/accounts/:id/statuses",
		"HEAD /api/v1/accounts/familiar_followers",
		"HEAD /api/v1/accounts/lookup",
		"HEAD /api/v1/accounts/relationships",
		"HEAD /api/v1/accounts/search",
		"HEAD /api/v1/accounts/verify_credentials",
		"HEAD /api/v1/announcements",
		"HEAD /api/v1/apps/verify_credentials",
		"HEAD /api/v1/blocks",
		"HEAD /api/v1/bookmarks",
		"HEAD /api/v1/conversations",
		"HEAD /api/v1/custom_emojis",
		"HEAD /api/v1/directory",
		"HEAD /api/v1/domain_blocks",
		"HEAD /api/v1/endorsements",
		"HEAD /api/v1/favourites",
		"HEAD /api/v1/featured_tags",
		"HEAD /api/v1/featured_tags/suggestions",
		"HEAD /api/v1/filters",
		"HEAD /api/v1/filters/:id",
		"HEAD /api/v1/follow_requests",
		"HEAD /api/v1/followed_tags",
		"HEAD /api/v1/instance",
		"HEAD /api/v1/instance/activity",
		"HEAD /api/v1/instance/domain_blocks",
		"HEAD /api/v1/instance/extended_description",
		"HEAD /api/v1/instance/peers",
		"HEAD /api/v1/instance/rules",
		"HEAD /api/v1/instance/translation_languages",
		"HEAD /api/v1/lists",
		"HEAD /api/v1/lists/:id",
		"HEAD /api/v1/lists/:id/accounts",
		"HEAD /api/v1/markers",
		"HEAD /api/v1/media/:id",
		"HEAD /api/v1/mutes",
		"HEAD /api/v1/notifications",
		"HEAD /api/v1/notifications/:id",
		"HEAD /api/v1/notifications/requests",
		"HEAD /api/v1/notifications/unread_count",
		"HEAD /api/v1/polls/:id",
		"HEAD /api/v1/preferences",
		"HEAD /api/v1/push/subscription",
		"HEAD /api/v1/scheduled_statuses",
		"HEAD /api/v1/scheduled_statuses/:id",
		"HEAD /api/v1/statuses/:id",
		"HEAD /api/v1/statuses/:id/context",
		"HEAD /api/v1/statuses/:id/favourited_by",
		"HEAD /api/v1/statuses/:id/history",
		"HEAD /api/v1/statuses/:id/reblogged_by",
		"HEAD /api/v1/statuses/:id/source",
		"HEAD /api/v1/streaming",
		"HEAD /api/v1/streaming/health",
		"HEAD /api/v1/suggestions",
		"HEAD /api/v1/tags/:id",
		"HEAD /api/v1/timelines/home",
		"HEAD /api/v1/timelines/list/:list_id",
		"HEAD /api/v1/timelines/public",
		"HEAD /api/v1/timelines/tag/:hashtag",
		"HEAD /api/v1/trends",
		"HEAD /api/v1/trends/links",
		"HEAD /api/v1/trends/statuses",
		"HEAD /api/v1/trends/tags",
		"HEAD /api/v2/filters",
		"HEAD /api/v2/filters/:filter_id/keywords",
		"HEAD /api/v2/filters/:filter_id/statuses",
		"HEAD /api/v2/filters/:id",
		"HEAD /api/v2/filters/keywords/:id",
		"HEAD /api/v2/filters/statuses/:id",
		"HEAD /api/v2/instance",
		"HEAD /api/v2/notifications/policy",
		"HEAD /api/v2/search",
		"HEAD /api/v2/suggestions",
		"HEAD /apple-touch-icon-precomposed.png",
		"HEAD /apple-touch-icon.png",
		"HEAD /favicon.ico",
		"HEAD /favicon.png",
		"HEAD /humans.txt",
		"HEAD /manifest.json",
		"HEAD /nodeinfo/2.0",
		"HEAD /nodeinfo/2.0.json",
		"HEAD /nodeinfo/2.1",
		"HEAD /nodeinfo/2.1.json",
		"HEAD /oauth/authorize",
		"HEAD /oauth/clients/:provider",
		"HEAD /oauth/clients/:provider/callback",
		"HEAD /oauth/clients/import/callback",
		"HEAD /oauth/clients/redirect",
		"HEAD /oauth/metadata",
		"HEAD /poco",
		"HEAD /register",
		"HEAD /register/:action",
		"HEAD /register/complete",
		"HEAD /robots.txt",
		"HEAD /security.txt",
		"HEAD /signin",
		"HEAD /signin/reset",
		"HEAD /signin/reset-code",
		"HEAD /signin/verify-email",
		"HEAD /signin/verify-email/:jwt",
		"HEAD /signout",
		"HEAD /sitemap.xml",
		"HEAD /startup",
		"HEAD /startup/:action",
		"PATCH /api/**",
		"PATCH /api/v1/accounts/update_credentials",
		"POST /.follower/new",
		"POST /.mailchimp/webhook/:userConnectionId",
		"POST /.masquerade",
		"POST /.ostatus/discover",
		"POST /.proxy",
		"POST /.searchQuery",
		"POST /.streamsource/webhook/:token",
		"POST /.stripe-connect/webhook/checkout",
		"POST /.stripe-connect/webhook/signup",
		"POST /:stream/:action",
		"POST /:stream/pub/inbox",
		"POST /@:userId",
		"POST /@:userId/:action",
		"POST /@:userId/export/finish",
		"POST /@:userId/export/start",
		"POST /@:userId/pub/inbox",
		"POST /@:userId/pub/outbox",
		"POST /@application/inbox",
		"POST /@guest",
		"POST /@guest/:action",
		"POST /@guest/delete/:privilegeId",
		"POST /@guest/identifier",
		"POST /@guest/signin",
		"POST /@guest/signin/jwt",
		"POST /@me/conversations",
		"POST /@me/conversations/:action",
		"POST /@me/delete",
		"POST /@me/intent/announce",
		"POST /@me/intent/create",
		"POST /@me/intent/dislike",
		"POST /@me/intent/follow",
		"POST /@me/intent/like",
		"POST /@me/newsfeed",
		"POST /@me/newsfeed/:action",
		"POST /@me/notifications",
		"POST /@me/notifications/:action",
		"POST /@me/outbox",
		"POST /@me/push-subscriptions",
		"POST /@me/settings",
		"POST /@me/settings/:action",
		"POST /@me/welcome/follow/:packId",
		"POST /@me/welcome/follow/:packId/account",
		"POST /@me/welcome/interests",
		"POST /@search/pub/inbox",
		"POST /@search_:searchId/pub/inbox",
		"POST /@service/inbox",
		"POST /admin/:param1",
		"POST /admin/:param1/:param2",
		"POST /admin/:param1/:param2/:param3",
		"POST /admin/reindex-activitystream-cache",
		"POST /admin/reindex-replies",
		"POST /admin/search-index/rebuild",
		"POST /api/**",
		"POST /api/v1/accounts",
		"POST /api/v1/accounts/:id/block",
		"POST /api/v1/accounts/:id/follow",
		"POST /api/v1/accounts/:id/mute",
		"POST /api/v1/accounts/:id/note",
		"POST /api/v1/accounts/:id/pin",
		"POST /api/v1/accounts/:id/remove_from_followers",
		"POST /api/v1/accounts/:id/unblock",
		"POST /api/v1/accounts/:id/unfollow",
		"POST /api/v1/accounts/:id/unmute",
		"POST /api/v1/accounts/:id/unpin",
		"POST /api/v1/announcements/:id/dismiss",
		"POST /api/v1/apps",
		"POST /api/v1/conversations/:id/read",
		"POST /api/v1/domain_blocks",
		"POST /api/v1/email/confirmation",
		"POST /api/v1/featured_tags",
		"POST /api/v1/filters",
		"POST /api/v1/follow_requests/:account_id/authorize",
		"POST /api/v1/follow_requests/:account_id/reject",
		"POST /api/v1/lists",
		"POST /api/v1/lists/:id/accounts",
		"POST /api/v1/markers",
		"POST /api/v1/notifications/clear",
		"POST /api/v1/notifications/dismiss",
		"POST /api/v1/notifications/requests/:id/accept",
		"POST /api/v1/notifications/requests/:id/dismiss",
		"POST /api/v1/notifications/requests/accept",
		"POST /api/v1/notifications/requests/dismiss",
		"POST /api/v1/polls/:id/votes",
		"POST /api/v1/push/subscription",
		"POST /api/v1/reports",
		"POST /api/v1/statuses",
		"POST /api/v1/statuses/:id/bookmark",
		"POST /api/v1/statuses/:id/favourite",
		"POST /api/v1/statuses/:id/mute",
		"POST /api/v1/statuses/:id/pin",
		"POST /api/v1/statuses/:id/reblog",
		"POST /api/v1/statuses/:id/translate",
		"POST /api/v1/statuses/:id/unbookmark",
		"POST /api/v1/statuses/:id/unfavourite",
		"POST /api/v1/statuses/:id/unmute",
		"POST /api/v1/statuses/:id/unpin",
		"POST /api/v1/statuses/:id/unreblog",
		"POST /api/v1/tags/:id/follow",
		"POST /api/v1/tags/:id/unfollow",
		"POST /api/v2/filters",
		"POST /api/v2/filters/:filter_id/keywords",
		"POST /api/v2/filters/:filter_id/statuses",
		"POST /api/v2/media",
		"POST /oauth/authorize",
		"POST /oauth/revoke",
		"POST /oauth/token",
		"POST /register",
		"POST /register/update",
		"POST /signin",
		"POST /signin/reset",
		"POST /signin/reset-code",
		"POST /signin/verify-email",
		"POST /signin/verify-email/:jwt",
		"POST /signout",
		"POST /startup",
		"POST /startup/:action",
		"PUT /api/**",
		"PUT /api/v1/announcements/:id/reactions/:name",
		"PUT /api/v1/filters/:id",
		"PUT /api/v1/lists/:id",
		"PUT /api/v1/media/:id",
		"PUT /api/v1/push/subscription",
		"PUT /api/v1/scheduled_statuses/:id",
		"PUT /api/v1/statuses/:id",
		"PUT /api/v2/filters/:id",
		"PUT /api/v2/filters/keywords/:id",
		"QUERY /.validate/password",
	}
}

// TestCorsMiddleware_PreflightMethods pins that the Mastodon API answers a browser preflight for every
// method it uses, that the rest of the site stays GET-only, and that neither allows credentials.
func TestCorsMiddleware_PreflightMethods(t *testing.T) {

	preflight := func(path string, method string) *httptest.ResponseRecorder {
		e := echo.New()
		e.Use(corsMiddleware())
		request := httptest.NewRequest(http.MethodOptions, path, nil)
		request.Header.Set("Origin", "https://client.example")
		request.Header.Set("Access-Control-Request-Method", method)
		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, request)
		return recorder
	}

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		recorder := preflight("/api/v1/statuses/1", method)
		require.Equal(t, http.StatusNoContent, recorder.Code, method)
		require.Contains(t, recorder.Header().Get("Access-Control-Allow-Methods"), method)
		require.Empty(t, recorder.Header().Get("Access-Control-Allow-Credentials"))
	}

	recorder := preflight("/@me/settings", http.MethodDelete)
	require.NotContains(t, recorder.Header().Get("Access-Control-Allow-Methods"), http.MethodDelete)
	require.Empty(t, recorder.Header().Get("Access-Control-Allow-Credentials"))
}
