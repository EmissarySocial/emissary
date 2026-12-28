package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestNewDigitalDome_ScoresSoftPathsButNotTheAppsRoute pins both halves of the soft-block policy: a
// missing file on a suspicious path still becomes a scored 403, and a client error on /api/v1/apps does not.
func TestNewDigitalDome_ScoresSoftPathsButNotTheAppsRoute(t *testing.T) {

	digitalDome := NewDigitalDome(func(*http.Request) string { return "203.0.113.9" })

	// A Mastodon client's refused app registration keeps its own status
	apps := httptest.NewRequest(http.MethodPost, "/api/v1/apps", nil)
	refused := digitalDome.HandleError(apps, derp.BadRequest("test", "Missing redirect_uris"))
	require.Equal(t, http.StatusBadRequest, derp.ErrorCode(refused))

	// A probe for a site backup is still scored as one
	backup := httptest.NewRequest(http.MethodGet, "/backup/site.zip", nil)
	probed := digitalDome.HandleError(backup, derp.NotFound("test", "Not found"))
	require.Equal(t, http.StatusForbidden, derp.ErrorCode(probed))
}

// TestNewDigitalDome_DeadLinksDoNotLockOutVisitors pins that six 404s on a page whose path merely
// contains a suspicious word keep their 404 and leave the visitor's IP unblocked (BUG-006097).
func TestNewDigitalDome_DeadLinksDoNotLockOutVisitors(t *testing.T) {

	paths := []string{
		"/blog-archive",
		"/newsletter-2025",
		"/@me/newsfeed/no-such-action",
		"/no-such-stream/sse/new-replies",
		"/api/v1/apps/no-such-app",
		"/blog/no-such-action",
	}

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {

			digitalDome := NewDigitalDome(func(*http.Request) string { return "203.0.113.9" })
			t.Cleanup(digitalDome.Close)

			// Follow the same dead link six times
			for range 6 {
				request := httptest.NewRequest(http.MethodGet, path, nil)
				result := digitalDome.HandleError(request, derp.NotFound("test", "Not found"))
				require.Equal(t, http.StatusNotFound, derp.ErrorCode(result))
			}

			// The home page still loads
			home := httptest.NewRequest(http.MethodGet, "/", nil)
			home.Header.Set("User-Agent", "Mozilla/5.0")
			require.NoError(t, digitalDome.VerifyRequest(home))
		})
	}
}
