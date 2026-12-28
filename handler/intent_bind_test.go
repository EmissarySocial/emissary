package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// TestPostIntent_Create_UnreadableBody answers 400 for a body that cannot be read, before any other work
func TestPostIntent_Create_UnreadableBody(t *testing.T) {

	request := httptest.NewRequest(http.MethodPost, "/@me/intent/create", strings.NewReader(`{"content":`))
	request.Header.Set("Content-Type", "application/json")
	ctx := &steranko.Context{Context: echo.New().NewContext(request, httptest.NewRecorder())}

	err := PostIntent_Create(ctx, nil, nil, nil)
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err), "a malformed body is the caller's mistake, not a server failure")
}
