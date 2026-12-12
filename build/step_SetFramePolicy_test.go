package build

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// applyAfterDefaultHeaders runs a step's behavior, then applies it to a response that
// already carries the headers middleware.SecurityHeaders sets
func applyAfterDefaultHeaders(t *testing.T, behavior PipelineBehavior) *httptest.ResponseRecorder {
	t.Helper()

	recorder := httptest.NewRecorder()
	header := recorder.Header()
	header.Set("X-Frame-Options", "SAMEORIGIN")
	header.Set("Content-Security-Policy", "frame-ancestors 'self'")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "strict-origin-when-cross-origin")

	result := NewPipelineResult()
	require.NotNil(t, behavior)
	behavior(&result)
	result.Apply(recorder)

	return recorder
}

// TestStepSetFramePolicy verifies that GET and POST both let any website frame the page
func TestStepSetFramePolicy(t *testing.T) {

	step := StepSetFramePolicy{Allow: "all"}

	behaviors := map[string]PipelineBehavior{
		"get":  step.Get(nil, nil),
		"post": step.Post(nil, nil),
	}

	for method, behavior := range behaviors {
		t.Run(method, func(t *testing.T) {
			header := applyAfterDefaultHeaders(t, behavior).Header()

			require.Equal(t, "frame-ancestors *", header.Get("Content-Security-Policy"))
			require.Empty(t, header.Values("X-Frame-Options"))

			// The other default headers are untouched
			require.Equal(t, "nosniff", header.Get("X-Content-Type-Options"))
			require.Equal(t, "strict-origin-when-cross-origin", header.Get("Referrer-Policy"))
		})
	}
}

// TestPipelineResult_Apply_EmptyHeaderRemoves verifies that an empty header value deletes the header
func TestPipelineResult_Apply_EmptyHeaderRemoves(t *testing.T) {

	behavior := Continue().
		WithHeader("Cache-Control", "no-store").
		WithoutHeader("Referrer-Policy")

	header := applyAfterDefaultHeaders(t, behavior).Header()

	require.Equal(t, "no-store", header.Get("Cache-Control"))
	require.Empty(t, header.Values("Referrer-Policy"))
	require.Equal(t, "SAMEORIGIN", header.Get("X-Frame-Options"))
}
