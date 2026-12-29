package httpcache

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestGetTTL_Limit confirms that a remote server cannot keep an entry for longer than one hour
func TestGetTTL_Limit(t *testing.T) {

	cache, _ := newTestCache(WithTTL(5 * time.Minute))

	// check asserts the TTL derived from one Cache-Control value
	check := func(cacheControl string, expected time.Duration) {
		t.Helper()
		require.Equal(t, expected, cache.getTTL(newTestResponse("", "Cache-Control", cacheControl)), cacheControl)
	}

	check("max-age=3599", 3599*time.Second)
	check("max-age=3600", time.Hour)
	check("max-age=3601", time.Hour)
	check("max-age=31536000", time.Hour)

	// RULE: A max-age too large for a time.Duration must not overflow into a negative TTL
	check("max-age=9223372036854775807", time.Hour)
}

// TestGetTTL_DefaultIsNotLimited confirms that the limit applies to the remote server, not to this cache's own default
func TestGetTTL_DefaultIsNotLimited(t *testing.T) {

	cache, _ := newTestCache(WithTTL(24 * time.Hour))
	require.Equal(t, 24*time.Hour, cache.getTTL(newTestResponse("")))
}

// TestSetResponse_EntrySize confirms that no entry is stored if it is larger than the limit
func TestSetResponse_EntrySize(t *testing.T) {

	const limit = 256 << 10

	// store saves one response, asserts that every entry is within the limit, and reports whether it can be read back
	store := func(t *testing.T, address string, response *http.Response) bool {
		t.Helper()

		cache, adapter := newTestCache()
		request := newTestRequest(t, address)
		cache.setResponse(request, response)

		for key, value := range adapter {
			require.LessOrEqual(t, len(key)+len(value), limit)
		}

		_, found := cache.getResponse(request)
		return found
	}

	address := "https://example.com/page"

	t.Run("LargeBody", func(t *testing.T) {
		require.True(t, store(t, address, newTestResponse(strings.Repeat("x", 200_000))))
	})

	t.Run("OversizedBody", func(t *testing.T) {
		require.False(t, store(t, address, newTestResponse(strings.Repeat("x", limit))))
	})

	t.Run("OversizedETag", func(t *testing.T) {
		require.False(t, store(t, address, newTestResponse("body", "ETag", strings.Repeat("x", limit))))
	})

	t.Run("OversizedVary", func(t *testing.T) {
		require.False(t, store(t, address, newTestResponse("body", "Vary", strings.Repeat("x", limit))))
	})

	t.Run("OversizedURL", func(t *testing.T) {
		require.False(t, store(t, address+"?q="+strings.Repeat("x", limit), newTestResponse("body")))
	})
}

// TestRoundTrip_OversizedResponseIsReturned confirms that a response too large to store still reaches the caller
func TestRoundTrip_OversizedResponseIsReturned(t *testing.T) {

	body := strings.Repeat("x", 500_000)
	middleware, fake, _ := newTestMiddleware(t, newTestResponse(body), nil)
	request := newTestRequest(t, "https://example.com/page")

	response, err := middleware.RoundTrip(request)
	require.NoError(t, err)

	received, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.Equal(t, len(body), len(received))

	// The response was not stored, so the next request goes to the server again
	fake.response = newTestResponse(body)
	_, err = middleware.RoundTrip(request)
	require.NoError(t, err)
	require.Equal(t, 2, fake.calls)
}
