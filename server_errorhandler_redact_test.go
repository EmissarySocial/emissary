package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/derp"
	"github.com/benpate/derp/reporters"
	"github.com/benpate/redact"
	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"
)

// capturingReporter keeps the errors that derp.Report fans out, so a test can inspect
// exactly what would have reached the console and the ErrorLog collection
type capturingReporter struct {
	reported []error
}

func (reporter *capturingReporter) Report(err error) {
	reporter.reported = append(reporter.reported, err)
}

// TestErrorHandler_RedactsCredentials confirms the header block in an error report
// carries no credential
func TestErrorHandler_RedactsCredentials(t *testing.T) {

	// errorHandler reports the inbound header block as a derp detail. derp stores
	// details verbatim and fans them out to the console AND the durable ErrorLog, so a
	// raw header block publishes the caller's cookie and bearer token. (BUG-64)

	reporter := &capturingReporter{}
	derp.SetReporters(reporter)
	defer derp.SetReporters(reporters.JSON{}) // derp's own init() default

	request := httptest.NewRequest(http.MethodGet, "https://example.com/missing", nil)
	request.Header.Set("Authorization", "Bearer super-secret-token")
	request.Header.Set("Cookie", "session=super-secret-cookie")
	request.Header.Set("Signature", `keyId="x",signature="super-secret-signature"`)
	request.Header.Set("Accept", "text/html")

	recorder := httptest.NewRecorder()
	ctx := echo.New().NewContext(request, recorder)

	// RULE: a 500, not a 401. Every IsUnauthorized branch returns before derp.Report,
	// so a 401 would pass this test without exercising the reporting path at all.
	errorHandler(derp.Internal("test", "Something broke"), ctx)

	require.Len(t, reporter.reported, 1, "the error must actually have been reported")

	serialized, marshalError := json.Marshal(reporter.reported[0])

	require.NoError(t, marshalError)
	require.NotContains(t, string(serialized), "super-secret", "no credential may reach a log")
	require.Contains(t, string(serialized), "text/html", "harmless headers are still worth reporting")
}

// TestErrorHandler_DoesNotMutateTheRequest guards the copy that redaction depends on
func TestErrorHandler_DoesNotMutateTheRequest(t *testing.T) {

	// Redacting in place would strip the credential from the live request, which the
	// rest of the response cycle is still using.
	reporter := &capturingReporter{}
	derp.SetReporters(reporter)
	defer derp.SetReporters(reporters.JSON{}) // derp's own init() default

	request := httptest.NewRequest(http.MethodGet, "https://example.com/missing", nil)
	request.Header.Set("Authorization", "Bearer still-needed")

	ctx := echo.New().NewContext(request, httptest.NewRecorder())

	errorHandler(derp.Internal("test", "Something broke"), ctx)

	require.Equal(t, "Bearer still-needed", request.Header.Get("Authorization"))
}

// TestErrorHandler_ReportsNoQueryValue reports which query parameters arrived, never what they
// held. A welcome link that fails stored its whole registration token in the ErrorLog (BUG-006027)
func TestErrorHandler_ReportsNoQueryValue(t *testing.T) {

	reporter := &capturingReporter{}
	derp.SetReporters(reporter)
	t.Cleanup(func() { derp.SetReporters(reporters.JSON{}) })

	request := httptest.NewRequest(http.MethodGet, "https://example.com/register/complete?token=SECRET-TOKEN&next=SECRET-NEXT", nil)
	ctx := echo.New().NewContext(request, httptest.NewRecorder())

	errorHandler(derp.Internal("test", "Something broke"), ctx)

	require.Len(t, reporter.reported, 1)
	secretcheck.RequireAbsent(t, reporter.reported[0], "SECRET-TOKEN")
	secretcheck.RequireAbsent(t, reporter.reported[0], "SECRET-NEXT")
	require.Contains(t, unescapedJSON(t, reporter.reported[0]), "url: https://example.com/register/complete?next="+redact.Placeholder+"&token="+redact.Placeholder)
}

// TestErrorHandler_RedactsACredentialInThePath reports the route's pattern in place of a path
// that carries a sign-in token or a webhook token
func TestErrorHandler_RedactsACredentialInThePath(t *testing.T) {

	check := func(pattern string, name string, path string) {

		t.Helper()

		reporter := &capturingReporter{}
		derp.SetReporters(reporter)
		t.Cleanup(func() { derp.SetReporters(reporters.JSON{}) })

		request := httptest.NewRequest(http.MethodGet, "https://example.com"+path, nil)
		ctx := echo.New().NewContext(request, httptest.NewRecorder())
		ctx.SetPath(pattern)
		ctx.SetParamNames(name)
		ctx.SetParamValues("SECRET-CREDENTIAL")

		errorHandler(derp.Internal("test", "Something broke"), ctx)

		require.Len(t, reporter.reported, 1, pattern)
		secretcheck.RequireAbsent(t, reporter.reported[0], "SECRET-CREDENTIAL")
		require.Contains(t, unescapedJSON(t, reporter.reported[0]), "url: https://example.com"+pattern, pattern)
	}

	check("/@guest/signin/:jwt", "jwt", "/@guest/signin/SECRET-CREDENTIAL")
	check("/.streamsource/webhook/:token", "token", "/.streamsource/webhook/SECRET-CREDENTIAL")
}

// TestErrorHandler_ReportsAnOrdinaryPath keeps the identifiers in a path that carries no credential
func TestErrorHandler_ReportsAnOrdinaryPath(t *testing.T) {

	reporter := &capturingReporter{}
	derp.SetReporters(reporter)
	t.Cleanup(func() { derp.SetReporters(reporters.JSON{}) })

	request := httptest.NewRequest(http.MethodGet, "https://example.com/@ada/outbox", nil)
	ctx := echo.New().NewContext(request, httptest.NewRecorder())
	ctx.SetPath("/@:userId/:action")
	ctx.SetParamNames("userId", "action")
	ctx.SetParamValues("ada", "outbox")

	errorHandler(derp.Internal("test", "Something broke"), ctx)

	require.Len(t, reporter.reported, 1)
	require.Contains(t, unescapedJSON(t, reporter.reported[0]), `"url: https://example.com/@ada/outbox"`)
}

// TestErrorHandler_CanceledRequestLogsNoQueryValue redacts the debug line written for a request
// whose client went away, which reaches the console instead of the ErrorLog
func TestErrorHandler_CanceledRequestLogsNoQueryValue(t *testing.T) {

	var buffer bytes.Buffer

	previousLogger := log.Logger
	previousLevel := zerolog.GlobalLevel()
	log.Logger = zerolog.New(&buffer)
	zerolog.SetGlobalLevel(zerolog.DebugLevel)

	t.Cleanup(func() {
		log.Logger = previousLogger
		zerolog.SetGlobalLevel(previousLevel)
	})

	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	request := httptest.NewRequest(http.MethodGet, "https://example.com/register/complete?token=SECRET-TOKEN", nil).WithContext(canceled)
	ctx := echo.New().NewContext(request, httptest.NewRecorder())

	errorHandler(derp.Internal("test", "Something broke"), ctx)

	require.Contains(t, buffer.String(), "Request canceled by client", "the debug line must actually have been written")
	require.NotContains(t, buffer.String(), "SECRET-TOKEN")
	require.Contains(t, buffer.String(), "token="+redact.Placeholder)
}

// TestReportedURL replaces every query value, and a path that carries a credential
func TestReportedURL(t *testing.T) {

	// check reports one request, routed to a pattern with the named parameters
	check := func(name string, target string, pattern string, params []string, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, target, nil)
			ctx := echo.New().NewContext(request, httptest.NewRecorder())
			ctx.SetPath(pattern)
			ctx.SetParamNames(params...)
			require.Equal(t, expected, reportedURL(ctx), target)
		})
	}

	redacted := redact.Placeholder

	// Query values are replaced, and each name is listed once in sorted order
	check("no query", "https://example.com/@ada/outbox", "/@:userId/outbox", []string{"userId"}, "https://example.com/@ada/outbox")
	check("query values", "https://example.com/x?token=SECRET", "/x", nil, "https://example.com/x?token="+redacted)
	check("sorted names", "https://example.com/x?b=2&a=1", "/x", nil, "https://example.com/x?a="+redacted+"&b="+redacted)
	check("repeated name", "https://example.com/x?a=1&a=2&a=3", "/x", nil, "https://example.com/x?a="+redacted)
	check("valueless name", "https://example.com/x?flag", "/x", nil, "https://example.com/x?flag="+redacted)
	check("empty name", "https://example.com/x?=orphan", "/x", nil, "https://example.com/x?="+redacted)
	check("escaped names", "https://example.com/x?na%20me=1&a%26b=2", "/x", nil, "https://example.com/x?a%26b="+redacted+"&na+me="+redacted)
	check("malformed pair", "https://example.com/x?bad=%zz&good=1", "/x", nil, "https://example.com/x?good="+redacted)
	check("empty query", "https://example.com/x?", "/x", nil, "https://example.com/x")

	// A path that carries a credential is replaced by the route's pattern
	check("sign-in link", "https://example.com/@guest/signin/SECRET?next=/home", "/@guest/signin/:jwt", []string{"jwt"}, "https://example.com/@guest/signin/:jwt?next="+redacted)
	check("webhook", "https://example.com/.streamsource/webhook/SECRET", "/.streamsource/webhook/:token", []string{"token"}, "https://example.com/.streamsource/webhook/:token")

	// A character that could break a log line is escaped
	check("escaped path", "https://example.com/a%20b%0Ac", "/:name", []string{"name"}, "https://example.com/a%20b%0Ac")
}

// FuzzReportedURL requires that no query value ever reaches the report
func FuzzReportedURL(f *testing.F) {

	f.Add("token=abc&next=/@me")
	f.Add("a=1&a=2")
	f.Add("=x&&;%zz")
	f.Add("\xff=\xfe")

	f.Fuzz(func(t *testing.T, rawQuery string) {

		request := httptest.NewRequest(http.MethodGet, "https://example.com/x", nil)
		request.URL.RawQuery = rawQuery
		ctx := echo.New().NewContext(request, httptest.NewRecorder())

		query := request.URL.Query() // A malformed pair is dropped, as it is in the report
		result, found := strings.CutPrefix(reportedURL(ctx), "https://example.com/x")
		require.True(t, found, rawQuery)

		if len(query) == 0 {
			require.Empty(t, result)
			return
		}

		require.True(t, strings.HasPrefix(result, "?"))

		pairs := strings.Split(result[1:], "&")
		require.Len(t, pairs, len(query), "one pair per parameter name")

		for _, pair := range pairs {

			name, value, found := strings.Cut(pair, "=")
			require.True(t, found, pair)
			require.Equal(t, redact.Placeholder, value, pair)

			unescaped, err := url.QueryUnescape(name)
			require.NoError(t, err, pair)
			require.Contains(t, query, unescaped, pair)
		}
	})
}

// unescapedJSON returns the JSON that derp-console prints for an error, with no HTML escaping
func unescapedJSON(t *testing.T, err error) string {

	t.Helper()

	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	require.NoError(t, encoder.Encode(err))

	return buffer.String()
}
