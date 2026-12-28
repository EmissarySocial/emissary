package consumer

import (
	"net/http"
	"testing"

	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestIsRetryablePushStatus retries only a push service that is busy or failing, never one that refused for good
func TestIsRetryablePushStatus(t *testing.T) {

	for _, code := range []int{http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable} {
		require.True(t, isRetryablePushStatus(code), "%d is worth another try", code)
	}

	for _, code := range []int{http.StatusCreated, http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusRequestEntityTooLarge} {
		require.False(t, isRetryablePushStatus(code), "%d will not change on a retry", code)
	}
}

// TestPushRetryArgs names one endpoint, and keeps what the task needs to find its domain and notification
func TestPushRetryArgs(t *testing.T) {

	original := mapof.Any{
		"hostname":       "example.com",
		"userId":         "64b7f0000000000000000001",
		"notificationId": "64b7f0000000000000000002",
	}

	retry := pushRetryArgs(original, "https://push.example/endpoint/1")

	require.Equal(t, "example.com", retry.GetString("hostname"))
	require.Equal(t, "64b7f0000000000000000001", retry.GetString("userId"))
	require.Equal(t, "64b7f0000000000000000002", retry.GetString("notificationId"))
	require.Equal(t, "https://push.example/endpoint/1", retry.GetString("endpoint"))
	require.Empty(t, original.GetString("endpoint"), "the original task's arguments are left alone")
}
