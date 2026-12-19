package geocoder

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/remote"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestIPAPICOM_Request confirms ip-api.com is called on its free endpoint without a key, and
// on its Pro endpoint with the key as a query parameter when one is set.
func TestIPAPICOM_Request(t *testing.T) {

	free := sendCaptured(t, NewIPAPICOM("").request, `{"lat":35.08,"lon":-106.65}`, http.StatusOK)
	require.Equal(t, "http://ip-api.com/json/216.224.124.125", free.request.URL.String())
	require.Empty(t, free.request.Header.Get("Authorization"))
	require.Equal(t, 35.08, free.result.GetFloat("lat"))

	pro := sendCaptured(t, NewIPAPICOM("ipapi-key").request, `{"lat":35.08,"lon":-106.65}`, http.StatusOK)
	require.Equal(t, "https://pro.ip-api.com/json/216.224.124.125?key=ipapi-key", pro.request.URL.String())
	require.Empty(t, pro.request.Header.Get("Authorization"))
	require.Equal(t, -106.65, pro.result.GetFloat("lon"))
}

// TestFREEIPAPICOM_Request confirms freeipapi.com is called on its free endpoint without a key,
// and on a paid server with the key as a Bearer token when one is set.
func TestFREEIPAPICOM_Request(t *testing.T) {

	free := sendCaptured(t, NewFREEIPAPICOM("").request, `{"latitude":35.08,"longitude":-106.65}`, http.StatusOK)
	require.Equal(t, "https://free.freeipapi.com/api/v1/json/216.224.124.125", free.request.URL.String())
	require.Empty(t, free.request.Header.Get("Authorization"))
	require.Equal(t, 35.08, free.result.GetFloat("latitude"))

	paid := sendCaptured(t, NewFREEIPAPICOM("freeipapi-key").request, `{"latitude":35.08,"longitude":-106.65}`, http.StatusOK)
	require.Equal(t, "https://us.freeipapi.com/api/json/216.224.124.125", paid.request.URL.String())
	require.Equal(t, "Bearer freeipapi-key", paid.request.Header.Get("Authorization"))
	require.Equal(t, -106.65, paid.result.GetFloat("longitude"))
}

// TestIP2LOCATIONIO_Request confirms IP2Location.io is called without a key when none is set,
// and with the key as a query parameter when one is.
func TestIP2LOCATIONIO_Request(t *testing.T) {

	keyless := sendCaptured(t, NewIP2LOCATIONIO("").request, `{"latitude":35.08,"longitude":-106.65}`, http.StatusOK)
	require.Equal(t, "https://api.ip2location.io/?ip=216.224.124.125", keyless.request.URL.String())
	require.Empty(t, keyless.request.Header.Get("Authorization"))
	require.Equal(t, 35.08, keyless.result.GetFloat("latitude"))

	keyed := sendCaptured(t, NewIP2LOCATIONIO("ip2location-key").request, `{"latitude":35.08,"longitude":-106.65}`, http.StatusOK)
	require.Equal(t, "https://api.ip2location.io/?ip=216.224.124.125&key=ip2location-key", keyed.request.URL.String())
	require.Empty(t, keyed.request.Header.Get("Authorization"))
	require.Equal(t, -106.65, keyed.result.GetFloat("longitude"))
}

// TestNetworkRequest_ErrorsOmitTheKey confirms a refused request reports neither key, whether
// it travelled in the query string or in a header.
func TestNetworkRequest_ErrorsOmitTheKey(t *testing.T) {

	ipapi := sendCaptured(t, NewIPAPICOM("ipapi-secret-key").request, `{"status":"fail"}`, http.StatusForbidden)
	require.Error(t, ipapi.err)
	secretcheck.RequireAbsent(t, ipapi.err, "ipapi-secret-key")

	freeipapi := sendCaptured(t, NewFREEIPAPICOM("freeipapi-secret-key").request, `{"error":true}`, http.StatusUnauthorized)
	require.Error(t, freeipapi.err)
	secretcheck.RequireAbsent(t, freeipapi.err, "freeipapi-secret-key")

	ip2location := sendCaptured(t, NewIP2LOCATIONIO("ip2location-secret-key").request, `{"error":{"error_code":10000,"error_message":"Invalid API key."}}`, http.StatusUnauthorized)
	require.Error(t, ip2location.err)
	secretcheck.RequireAbsent(t, ip2location.err, "ip2location-secret-key")
}

// capturedRequest is what sendCaptured saw and returned for one request.
type capturedRequest struct {
	request *http.Request
	result  mapof.Any
	err     error
}

// sendCaptured sends one lookup through a fake transport that answers with the given body and
// status, and returns the request it received. Nothing reaches the network.
func sendCaptured(t *testing.T, build func(string, *mapof.Any) *remote.Transaction, body string, status int) capturedRequest {

	t.Helper()

	var captured capturedRequest
	captured.result = mapof.NewAny()

	transport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		captured.request = request
		return &http.Response{
			StatusCode: status,
			Status:     http.StatusText(status),
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    request,
		}, nil
	})

	captured.err = build("216.224.124.125", &captured.result).
		WithRoundTripper(func(http.RoundTripper) http.RoundTripper { return transport }).
		Send()

	if status == http.StatusOK {
		require.NoError(t, captured.err)
	}

	require.NotNil(t, captured.request, "the request never reached the transport")
	return captured
}

// roundTripFunc lets a function stand in for an http.RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip implements http.RoundTripper.
func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}
