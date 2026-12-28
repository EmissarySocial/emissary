package stripe

import (
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/stripe/stripe-go/v78"
)

// fakeStripeAnswer is the status and body that the fake Stripe API returns for one route
type fakeStripeAnswer struct {
	status int
	body   string
}

// fakeStripeRequest records one request that the fake Stripe API received
type fakeStripeRequest struct {
	route   string // "METHOD /path"
	version string // the Stripe-Version header it sent
}

// fakeStripe is a Stripe API that answers each "METHOD /path" from its routes, and 404 for any other
type fakeStripe struct {
	lock     sync.Mutex
	routes   map[string]fakeStripeAnswer
	requests []fakeStripeRequest
}

// TestMain points every Stripe call in this package at a fake that refuses everything, so no test reaches Stripe
func TestMain(m *testing.M) {

	server := httptest.NewServer(newFakeStripe(nil))
	stripeBackends = fakeStripeBackends(server)

	code := m.Run()

	server.Close()
	os.Exit(code)
}

// useFakeStripe points this package's Stripe calls at a fake Stripe API until the test ends
func useFakeStripe(t *testing.T, routes map[string]fakeStripeAnswer) *fakeStripe {

	t.Helper()

	fake := newFakeStripe(routes)
	server := httptest.NewServer(fake)
	previous := stripeBackends
	stripeBackends = fakeStripeBackends(server)

	t.Cleanup(func() {
		stripeBackends = previous
		server.Close()
	})

	return fake
}

// newFakeStripe returns a fake Stripe API that answers from the provided routes
func newFakeStripe(routes map[string]fakeStripeAnswer) *fakeStripe {
	return &fakeStripe{routes: routes, requests: make([]fakeStripeRequest, 0)}
}

// ServeHTTP records the request and writes the answer for its route
func (fake *fakeStripe) ServeHTTP(response http.ResponseWriter, request *http.Request) {

	route := request.Method + " " + request.URL.Path

	fake.lock.Lock()
	fake.requests = append(fake.requests, fakeStripeRequest{route: route, version: request.Header.Get("Stripe-Version")})
	answer, exists := fake.routes[route]
	fake.lock.Unlock()

	if !exists {
		answer = fakeStripeAnswer{status: http.StatusNotFound, body: `{"error":{"type":"invalid_request_error","message":"No such resource"}}`}
	}

	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(answer.status)
	_, _ = response.Write([]byte(answer.body)) // the test inspects the request, not this write
}

// received returns a copy of every request the fake Stripe API has received
func (fake *fakeStripe) received() []fakeStripeRequest {

	fake.lock.Lock()
	defer fake.lock.Unlock()

	return append([]fakeStripeRequest{}, fake.requests...)
}

// fakeStripeBackends returns stripe-go backends that call the provided server once, and log nothing
func fakeStripeBackends(server *httptest.Server) *stripe.Backends {

	backend := stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{
		URL:               stripe.String(server.URL),
		HTTPClient:        server.Client(),
		MaxNetworkRetries: stripe.Int64(0),
		LeveledLogger:     &stripe.LeveledLogger{Level: stripe.LevelNull},
	})

	return &stripe.Backends{API: backend, Connect: backend, Uploads: backend}
}
