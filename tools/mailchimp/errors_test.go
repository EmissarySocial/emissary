package mailchimp

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestDescribeError_KeepsStatusAndSentence guards the two things the connect task reads from a
// failed setup call
func TestDescribeError_KeepsStatusAndSentence(t *testing.T) {

	// The status chooses the connection's state, and the root message is the sentence the
	// settings page shows.  Both have to survive the service's own wrapper.
	for _, statusCode := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests} {

		server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
			response.WriteHeader(statusCode)
		}))

		err := testClient(server.URL).Ping()
		server.Close()

		require.Error(t, err)

		wrapped := derp.Wrap(err, "service.UserConnection.Connect", "Unable to connect to Mailchimp")

		require.Equal(t, statusCode, derp.ErrorCode(wrapped), "the status must outlive its wrappers")
		require.Contains(t, derp.RootMessage(wrapped), "Mailchimp", "the sentence must outlive its wrappers")
		require.NotContains(t, derp.RootMessage(wrapped), "Unable to", "the root is the sentence, not the wrapper")
	}
}

// TestDescribeError_RateLimitIsRetried confirms a 429 reads as one, so the queue waits rather
// than giving up
func TestDescribeError_RateLimitIsRetried(t *testing.T) {

	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusTooManyRequests)
	}))

	defer server.Close()

	isTooMany, _ := derp.IsTooManyRequests(testClient(server.URL).Ping())
	require.True(t, isTooMany)
}

// TestDescribeError_TransientFailuresAreNotClientErrors confirms a failure the User cannot fix
// does not pose as one they can
func TestDescribeError_TransientFailuresAreNotClientErrors(t *testing.T) {

	// A 500 from Mailchimp is not the User's input being wrong, so it keeps its cause and
	// reads as a failure the queue retries, rather than as an instruction they cannot act on.

	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusInternalServerError)
	}))

	defer server.Close()

	err := testClient(server.URL).Ping()

	require.Error(t, err)
	require.False(t, derp.IsClientError(err))
}

// TestValidateAPIKey_MessageIsTheRoot confirms an entry check reads through a wrapper
func TestValidateAPIKey_MessageIsTheRoot(t *testing.T) {

	wrapped := derp.Wrap(ValidateAPIKey(""), "service.UserConnection.Save", "Unable to connect to Mailchimp")

	require.True(t, derp.IsValidation(wrapped))
	require.Contains(t, derp.RootMessage(wrapped), "required")
}

// TestDescribeError_OtherRefusalsAreNotRetried confirms a request Mailchimp refuses outright
// reads as a client error, so the connect task records it instead of retrying it forever
func TestDescribeError_OtherRefusalsAreNotRetried(t *testing.T) {

	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusBadRequest)
	}))

	defer server.Close()

	err := testClient(server.URL).Ping()

	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
}
