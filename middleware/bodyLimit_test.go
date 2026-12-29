package middleware

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// invokeBodyLimit sends a body through the given middleware to a handler that reads all of it, and returns
// the number of bytes the handler read
func invokeBodyLimit(t *testing.T, limiter echo.MiddlewareFunc, contentType string, size int, chunked bool) (int, error) {

	t.Helper()

	request := httptest.NewRequest(http.MethodPost, "https://emissary.example/oauth/token", strings.NewReader(strings.Repeat("x", size)))
	request.Header.Set(echo.HeaderContentType, contentType)

	// A chunked request does not say how long it is
	if chunked {
		request.ContentLength = -1
	}

	read := 0

	handler := func(ctx echo.Context) error {
		body, err := io.ReadAll(ctx.Request().Body)
		read = len(body)
		return err
	}

	err := limiter(handler)(echo.New().NewContext(request, httptest.NewRecorder()))
	return read, err
}

// TestBodyLimit_Sizes verifies each limit at its edge, whether or not the request declares its length
func TestBodyLimit_Sizes(t *testing.T) {

	// Small limits stand in for the real ones: 1 KB for text, and 2 KB for uploads
	limiter := bodyLimit("1KiB", "2KiB")
	const multipart = "multipart/form-data; boundary=abc"

	accepts := func(contentType string, size int) {
		t.Helper()
		for _, chunked := range []bool{false, true} {
			read, err := invokeBodyLimit(t, limiter, contentType, size, chunked)
			require.NoError(t, err, "%s, %d bytes, chunked=%v", contentType, size, chunked)
			require.Equal(t, size, read)
		}
	}

	refuses := func(contentType string, size int) {
		t.Helper()
		for _, chunked := range []bool{false, true} {
			read, err := invokeBodyLimit(t, limiter, contentType, size, chunked)

			var httpError *echo.HTTPError
			require.True(t, errors.As(err, &httpError), "%s, %d bytes, chunked=%v: %v", contentType, size, chunked, err)
			require.Equal(t, http.StatusRequestEntityTooLarge, httpError.Code)
			require.LessOrEqual(t, read, 2048, "the handler never sees more than the limit")
		}
	}

	accepts("application/json", 0)
	accepts("application/json", 1024)
	refuses("application/json", 1025)
	refuses("application/x-www-form-urlencoded", 1025)

	// A missing or invalid type gets the smaller limit, and so does any other multipart kind
	refuses("", 1025)
	refuses("multipart/form-data; boundary", 1025)
	refuses("multipart/mixed; boundary=abc", 1025)

	accepts(multipart, 2048)
	refuses(multipart, 2049)
	accepts("Multipart/Form-Data; boundary=abc", 2048)
}

// TestBodyLimit_Default verifies the real limits: 10 MB for text, and a larger one for uploads
func TestBodyLimit_Default(t *testing.T) {

	const tenMegabytes = 10 << 20
	limiter := BodyLimit()

	_, err := invokeBodyLimit(t, limiter, "application/json", tenMegabytes, false)
	require.NoError(t, err)

	_, err = invokeBodyLimit(t, limiter, "application/json", tenMegabytes+1, false)
	require.Error(t, err)

	_, err = invokeBodyLimit(t, limiter, "multipart/form-data; boundary=abc", tenMegabytes+1, false)
	require.NoError(t, err)
}
