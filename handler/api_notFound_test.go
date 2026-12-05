package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// TestAPINotFound confirms an unmatched API path gets a JSON 404 while a registered route still wins.
func TestAPINotFound(t *testing.T) {

	// Register one real route alongside the catch-all, as server.go does
	e := echo.New()
	e.GET("/api/v1/instance", func(ctx echo.Context) error { return ctx.NoContent(http.StatusOK) })
	e.GET("/api/**", APINotFound)
	e.HEAD("/api/**", APINotFound)

	// An unknown path falls through to the catch-all
	unknown := httptest.NewRecorder()
	e.ServeHTTP(unknown, httptest.NewRequest(http.MethodGet, "/api/v1/timelines/link", nil))
	require.Equal(t, http.StatusNotFound, unknown.Code)
	require.Contains(t, unknown.Header().Get(echo.HeaderContentType), echo.MIMEApplicationJSON)
	require.JSONEq(t, `{"error":"Not found"}`, unknown.Body.String())

	// HEAD answers the same status with no body
	head := httptest.NewRecorder()
	e.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/api/v1/zzz", nil))
	require.Equal(t, http.StatusNotFound, head.Code)

	// A registered route beats the wildcard
	known := httptest.NewRecorder()
	e.ServeHTTP(known, httptest.NewRequest(http.MethodGet, "/api/v1/instance", nil))
	require.Equal(t, http.StatusOK, known.Code)
}

// TestGetTranslationLanguages confirms the translation language list is an empty JSON object
func TestGetTranslationLanguages(t *testing.T) {

	e := echo.New()
	e.GET("/api/v1/instance/translation_languages", GetTranslationLanguages)
	e.GET("/api/**", APINotFound)

	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/instance/translation_languages", nil))

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Contains(t, recorder.Header().Get(echo.HeaderContentType), echo.MIMEApplicationJSON)
	require.JSONEq(t, `{}`, recorder.Body.String())
}

// TestGetEmptyList confirms the routes toot lacks answer an empty JSON array
func TestGetEmptyList(t *testing.T) {

	e := echo.New()
	e.GET("/api/v1/trends/tags", GetEmptyList)
	e.GET("/api/v1/suggestions", GetEmptyList)
	e.GET("/api/**", APINotFound)

	for _, path := range []string{"/api/v1/trends/tags", "/api/v1/suggestions"} {
		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))

		require.Equal(t, http.StatusOK, recorder.Code, path)
		require.JSONEq(t, `[]`, recorder.Body.String(), path)
	}
}

// TestAPINotFound_Bytes pins the exact response for every method, with no router in front
func TestAPINotFound_Bytes(t *testing.T) {

	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		recorder := httptest.NewRecorder()
		ctx := echo.New().NewContext(httptest.NewRequest(method, "/api/v9/nothing?x=%ff", nil), recorder)

		// The handler writes the 404 itself and returns nil, so errorHandler never reports it
		require.NoError(t, APINotFound(ctx), method)
		require.Equal(t, http.StatusNotFound, recorder.Code, method)
		require.Equal(t, "application/json", recorder.Header().Get(echo.HeaderContentType), method)
		require.Equal(t, "{\"error\":\"Not found\"}\n", recorder.Body.String(), method)
	}
}

// TestAPINotFound_WildcardDepth pins which paths the "/api/**" route claims
func TestAPINotFound_WildcardDepth(t *testing.T) {

	e := echo.New()
	e.GET("/api/**", APINotFound)

	// check requests one path and compares the status
	check := func(path string, expected int) {
		t.Helper()
		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, expected, recorder.Code, path)
	}

	check("/api/v1", http.StatusNotFound)
	check("/api/v1/a/b/c/d/e/f", http.StatusNotFound)
	check("/api/", http.StatusNotFound)
	check("/api/%00", http.StatusNotFound)

	// Each of these is echo's own 404, with echo's body, because the route does not match
	for _, path := range []string{"/api", "/apix", "/API/v1"} {
		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusNotFound, recorder.Code, path)
		require.JSONEq(t, `{"message":"Not Found"}`, recorder.Body.String(), path)
	}
}
