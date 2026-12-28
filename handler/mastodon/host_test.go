package mastodon

import (
	"net/http"
	"net/http/httptest"
	"testing"

	tootecho "github.com/benpate/toot-echo"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// TestWithTrustedHost confirms that, after toot-echo's WithHost, a handler sees the hostname the
// server trusts, and not an X-Forwarded-Host that the server does not trust
func TestWithTrustedHost(t *testing.T) {

	// Step 1: Mirror the server's rule: X-Forwarded-Host counts only when the proxy is trusted
	hostnameFor := func(trustProxy bool) func(*http.Request) string {
		return func(request *http.Request) string {
			if forwarded := request.Header.Get("X-Forwarded-Host"); trustProxy && forwarded != "" {
				return forwarded
			}
			return request.Host
		}
	}

	// Step 2: Run a request through WithHost, then WithTrustedHost, as toot-echo's Register does
	seenHost := func(trustProxy bool) string {

		request := httptest.NewRequest(http.MethodGet, "/api/v1/timelines/home", nil)
		request.Host = "a.example"
		request.Header.Set("X-Forwarded-Host", "b.example")

		seen := ""
		handler := func(ctx echo.Context) error {
			seen = ctx.Request().Header.Get("Host")
			return nil
		}

		chain := tootecho.WithHost(WithTrustedHost(hostnameFor(trustProxy))(handler))
		require.NoError(t, chain(echo.New().NewContext(request, httptest.NewRecorder())))

		return seen
	}

	// Step 3: Without a trusted proxy, domain A's request stays on domain A
	require.Equal(t, "a.example", seenHost(false), "an untrusted X-Forwarded-Host is ignored")

	// Step 4: Behind a trusted proxy, the forwarded hostname is used, as before
	require.Equal(t, "b.example", seenHost(true), "a trusted X-Forwarded-Host is used")
}
