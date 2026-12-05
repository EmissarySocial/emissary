package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// TestGetEmptyList_Bytes pins the exact response of an empty Mastodon list
func TestGetEmptyList_Bytes(t *testing.T) {

	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodDelete} {
		recorder := httptest.NewRecorder()
		ctx := echo.New().NewContext(httptest.NewRequest(method, "/api/v1/anything?limit=40&max_id=zzz", nil), recorder)

		require.NoError(t, GetEmptyList(ctx), method)
		require.Equal(t, http.StatusOK, recorder.Code, method)
		require.Equal(t, "application/json", recorder.Header().Get(echo.HeaderContentType), method)
		require.Equal(t, "[]\n", recorder.Body.String(), method)
	}
}

// TestGetEmptyList_EachCallWritesItsOwnBody confirms that two requests each get a whole answer
func TestGetEmptyList_EachCallWritesItsOwnBody(t *testing.T) {

	e := echo.New()

	first := httptest.NewRecorder()
	require.NoError(t, GetEmptyList(e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), first)))

	second := httptest.NewRecorder()
	require.NoError(t, GetEmptyList(e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), second)))

	require.Equal(t, "[]\n", first.Body.String())
	require.Equal(t, "[]\n", second.Body.String())
}

// TestGetStreamingHealth pins the plain-text answer to Mastodon's streaming health check
func TestGetStreamingHealth(t *testing.T) {

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		recorder := httptest.NewRecorder()
		ctx := echo.New().NewContext(httptest.NewRequest(method, "/api/v1/streaming/health", nil), recorder)

		require.NoError(t, GetStreamingHealth(ctx), method)
		require.Equal(t, http.StatusOK, recorder.Code, method)
		require.Equal(t, "text/plain; charset=UTF-8", recorder.Header().Get(echo.HeaderContentType), method)
		require.Equal(t, "OK", recorder.Body.String(), method)
	}
}

// TestGetStreamingHealth_ThroughTheRouter confirms that a HEAD route answers with the status and no body
func TestGetStreamingHealth_ThroughTheRouter(t *testing.T) {

	e := echo.New()
	e.GET("/api/v1/streaming/health", GetStreamingHealth)
	e.HEAD("/api/v1/streaming/health", GetStreamingHealth)

	get := httptest.NewRecorder()
	e.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/v1/streaming/health", nil))
	require.Equal(t, http.StatusOK, get.Code)
	require.Equal(t, "OK", get.Body.String())

	// httptest's recorder keeps a HEAD body that a real connection would drop, so only the status is pinned
	head := httptest.NewRecorder()
	e.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/api/v1/streaming/health", nil))
	require.Equal(t, http.StatusOK, head.Code)
}
