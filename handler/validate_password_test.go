package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// queryValidatePassword sends the provided body to QueryValidatePassword and returns its status and answer.
func queryValidatePassword(t *testing.T, body string) (int, map[string]any) {

	request := httptest.NewRequest(MethodQuery, "/.validate/password", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	ctx := &steranko.Context{Context: echo.New().NewContext(request, recorder)}

	// unusedSession panics on any database work, which a password check never does
	require.NoError(t, QueryValidatePassword(ctx, &service.Factory{}, unusedSession{}))

	result := map[string]any{}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result))
	return recorder.Code, result
}

// TestQueryValidatePassword checks each password against steranko's default 8-character policy.
func TestQueryValidatePassword(t *testing.T) {

	test := func(name string, password string, valid bool, message string) {
		t.Run(name, func(t *testing.T) {
			body := url.Values{"field": {"password"}, "value": {password}}.Encode()
			code, result := queryValidatePassword(t, body)

			require.Equal(t, http.StatusOK, code)
			require.Equal(t, valid, result["valid"])
			require.Equal(t, message, result["message"])
		})
	}

	test("too short", "seven77", false, "Minimum length is 8")
	test("long enough", "eight888", true, "")
	test("counted in characters, not bytes", "éééé", false, "Minimum length is 8")
	test("empty", "", false, "Value is required")
}

// TestQueryValidatePassword_TooLong refuses a body over the limit without reading the rest.
func TestQueryValidatePassword_TooLong(t *testing.T) {

	code, result := queryValidatePassword(t, "value="+strings.Repeat("a", maxValidatePasswordBody))

	require.Equal(t, http.StatusOK, code)
	require.Equal(t, false, result["valid"])
	require.Equal(t, "Password is too long", result["message"])
}

// TestQueryValidatePassword_BadEncoding refuses a body that is not URL-encoded.
func TestQueryValidatePassword_BadEncoding(t *testing.T) {

	code, result := queryValidatePassword(t, "value=%zz")

	require.Equal(t, http.StatusBadRequest, code)
	require.Equal(t, false, result["valid"])
}
