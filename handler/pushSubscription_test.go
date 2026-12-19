package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestReadPushSubscriptionRequest reads one JSON subscription, and refuses a body with anything after it
func TestReadPushSubscriptionRequest(t *testing.T) {

	// read decodes one request body
	read := func(body string) (pushSubscriptionRequest, error) {
		request := httptest.NewRequest(http.MethodPost, "/@me/push-subscriptions", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		return readPushSubscriptionRequest(request)
	}

	valid := `{"endpoint":"https://push.example/abc","keys":{"p256dh":"BKey","auth":"Auth"}}`

	result, err := read(valid)
	require.NoError(t, err)
	require.Equal(t, "https://push.example/abc", result.Endpoint)
	require.Equal(t, "BKey", result.Keys.P256DH)
	require.Equal(t, "Auth", result.Keys.Auth)

	_, err = read(valid + "\n")
	require.NoError(t, err, "trailing whitespace is fine")

	for name, body := range map[string]string{
		"Garbage":      valid + "GARBAGE",
		"SecondObject": valid + `{"endpoint":"https://evil.example"}`,
		"NotJSON":      "endpoint=https://push.example",
		"Empty":        "",
	} {
		_, err := read(body)
		require.True(t, derp.IsBadRequest(err), name)
	}
}
