package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mw "github.com/EmissarySocial/emissary/middleware"
	"github.com/benpate/derp"
	"github.com/benpate/derp/reporters"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// TestBodyLimit_Responses verifies what a client receives for a body that is too large, through the
// server's own error handler, and that a handler never reads one whole
func TestBodyLimit_Responses(t *testing.T) {

	derp.SetReporters(&capturingReporter{})
	defer derp.SetReporters(reporters.JSON{}) // derp's own init() default

	const limit = 10 << 20
	largest := 0

	// Register in the same order as main
	e := echo.New()
	e.HTTPErrorHandler = errorHandler
	e.Pre(mw.SecurityHeaders())
	e.Pre(mw.BodyLimit())
	e.POST("/read", func(ctx echo.Context) error {
		body, err := io.ReadAll(ctx.Request().Body)
		largest = max(largest, len(body))

		if err != nil {
			return derp.Wrap(err, "test", "Reading request body")
		}

		return ctx.NoContent(http.StatusNoContent)
	})

	// post sends a body of the given size, and returns the status code
	post := func(path string, size int, declared bool) int {
		t.Helper()

		request := httptest.NewRequest(http.MethodPost, "https://example.com"+path, strings.NewReader(strings.Repeat("x", size)))
		request.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)

		if !declared {
			request.ContentLength = -1
		}

		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, request)
		return recorder.Code
	}

	require.Equal(t, http.StatusNoContent, post("/read", limit, true))
	require.Equal(t, http.StatusRequestEntityTooLarge, post("/read", limit+1, true))

	// A body that does not declare its length is stopped while the handler reads it
	require.Equal(t, http.StatusRequestEntityTooLarge, post("/read", 3*limit, false))
	require.Equal(t, limit, largest)

	// The limit applies before routing, so an unknown address costs no more
	require.Equal(t, http.StatusRequestEntityTooLarge, post("/no-such-route", limit+1, true))
}
