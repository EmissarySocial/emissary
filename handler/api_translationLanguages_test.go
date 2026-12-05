package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// TestGetTranslationLanguages_Bytes pins the exact response: an empty JSON object, never null or a list
func TestGetTranslationLanguages_Bytes(t *testing.T) {

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		recorder := httptest.NewRecorder()
		ctx := echo.New().NewContext(httptest.NewRequest(method, "/api/v1/instance/translation_languages?x=1", nil), recorder)

		require.NoError(t, GetTranslationLanguages(ctx), method)
		require.Equal(t, http.StatusOK, recorder.Code, method)
		require.Equal(t, "application/json", recorder.Header().Get(echo.HeaderContentType), method)
		require.Equal(t, "{}\n", recorder.Body.String(), method)
	}
}

// TestGetTranslationLanguages_IgnoresTheRequest confirms that no header or body changes the answer
func TestGetTranslationLanguages_IgnoresTheRequest(t *testing.T) {

	request := httptest.NewRequest(http.MethodGet, "/api/v1/instance/translation_languages", nil)
	request.Header.Set("Accept", "text/html")
	request.Header.Set("Accept-Language", "fr")
	request.Header.Set("Authorization", "Bearer not-a-token")

	recorder := httptest.NewRecorder()
	require.NoError(t, GetTranslationLanguages(echo.New().NewContext(request, recorder)))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "{}\n", recorder.Body.String())
}
