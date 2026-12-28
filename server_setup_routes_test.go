package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/server"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// setupTestStorage is a config.Storage that holds one empty configuration and never changes it
type setupTestStorage struct{}

// Subscribe returns a channel that never publishes
func (setupTestStorage) Subscribe() <-chan config.Config { return make(chan config.Config) }

// Read returns an empty configuration
func (setupTestStorage) Read() (config.Config, error) { return config.Config{}, nil }

// Write returns the configuration it was given
func (setupTestStorage) Write(value config.Config) (config.Config, error) { return value, nil }

// Close does nothing
func (setupTestStorage) Close() {}

// makeSetupTestRoutes returns the setup console's routes, built on an empty configuration
func makeSetupTestRoutes(t *testing.T) *echo.Echo {
	t.Helper()

	subscription := make(chan config.Config)
	t.Cleanup(func() { close(subscription) })

	factory := server.NewSetupFactory(setupTestStorage{}, config.Config{}, subscription, embeddedFiles)

	e := echo.New()
	e.HTTPErrorHandler = errorHandler
	makeSetupRoutes(factory, e)

	return e
}

// serveSetup sends one request through the setup console and returns the response
func serveSetup(e *echo.Echo, method string, path string, remoteAddr string) *httptest.ResponseRecorder {

	request := httptest.NewRequest(method, path, nil)
	request.Host = "localhost:8888"
	request.RemoteAddr = remoteAddr

	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, request)

	return recorder
}

// TestSetupRoutes_ServeNoSecrets verifies that the routes that returned the whole configuration and
// signed in a made-up owner are not registered
func TestSetupRoutes_ServeNoSecrets(t *testing.T) {

	e := makeSetupTestRoutes(t)

	// The index page still answers, which proves the request passed the middleware
	index := serveSetup(e, http.MethodGet, "/", "127.0.0.1:4000")
	require.Equal(t, http.StatusOK, index.Code)

	// GET /config served every master key, connect string, and password
	config := serveSetup(e, http.MethodGet, "/config", "127.0.0.1:4000")
	require.Equal(t, http.StatusNotFound, config.Code)
	require.NotContains(t, config.Body.String(), "masterKey")

	// POST /domains/:domain/signin signed in a made-up owner
	signin := serveSetup(e, http.MethodPost, "/domains/0/signin", "127.0.0.1:4000")
	require.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, signin.Code)
	require.Empty(t, signin.Result().Cookies())
}

// TestSetupRoutes_RefusePublicPeers verifies that a spoofed "localhost" Host from a public address
// is refused by the setup console, and that a Docker gateway address is admitted
func TestSetupRoutes_RefusePublicPeers(t *testing.T) {

	e := makeSetupTestRoutes(t)

	// A public peer gets the same 404 as any unknown route
	public := serveSetup(e, http.MethodGet, "/", "203.0.113.5:4000")
	require.Equal(t, http.StatusNotFound, public.Code)
	require.Empty(t, public.Body.String())

	// The Docker bridge gateway is how a published port arrives
	docker := serveSetup(e, http.MethodGet, "/", "172.17.0.1:4000")
	require.Equal(t, http.StatusOK, docker.Code)
}
