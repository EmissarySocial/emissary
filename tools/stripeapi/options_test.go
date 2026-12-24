package stripeapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/benpate/remote"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v78"
)

// TestAPIVersion confirms that the option asks Stripe for the API version that stripe-go decodes
func TestAPIVersion(t *testing.T) {

	received := ""

	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		received = request.Header.Get("Stripe-Version")
		response.WriteHeader(http.StatusNoContent)
	}))

	t.Cleanup(server.Close)

	err := remote.Get(server.URL).
		AllowPrivateIPs(true).
		With(APIVersion()).
		Send()

	require.NoError(t, err)
	require.Equal(t, stripe.APIVersion, received)
	require.Equal(t, "2024-04-10", received, "a new pin changes the shape of every Stripe response; review the stripeapi callers")
}

// TestConnectedAccount confirms that the option names the connected account, and sends nothing without one
func TestConnectedAccount(t *testing.T) {

	received := []string{}

	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		received = append(received, request.Header.Get("Stripe-Account"))
		response.WriteHeader(http.StatusNoContent)
	}))

	t.Cleanup(server.Close)

	require.NoError(t, remote.Get(server.URL).AllowPrivateIPs(true).With(ConnectedAccount("acct_123")).Send())
	require.NoError(t, remote.Get(server.URL).AllowPrivateIPs(true).With(ConnectedAccount("")).Send())
	require.Equal(t, []string{"acct_123", ""}, received)
}

// TestAPIVersionV2 confirms that the option asks Stripe for the pinned Accounts v2 version, not stripe-go's
func TestAPIVersionV2(t *testing.T) {

	received := ""

	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		received = request.Header.Get("Stripe-Version")
		response.WriteHeader(http.StatusNoContent)
	}))

	t.Cleanup(server.Close)

	require.NoError(t, remote.Get(server.URL).AllowPrivateIPs(true).With(APIVersionV2()).Send())
	require.Equal(t, "2026-12-16.endive", received, "a new pin changes the shape of every Accounts v2 request; review the stripeapi callers")
}
