package consumer

import (
	"errors"
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// TestReactionLoadResult_RateLimited confirms that a 429 reschedules the task, although it is a 4xx.
func TestReactionLoadResult_RateLimited(t *testing.T) {

	for _, err := range []error{tooManyRequests("45"), tooManyRequests(""), derp.Wrap(tooManyRequests("45"), "test", "wrapped")} {
		result := reactionLoadResult(err)
		require.Equal(t, queue.ResultStatusRequeue, result.Status)
		require.NoError(t, result.Error)
	}
}

// TestReactionLoadResult_FinalAnswers confirms that a refusal, or a 2xx that is not ActivityPub,
// ends the task without an error, so that nothing is retried or reported.
func TestReactionLoadResult_FinalAnswers(t *testing.T) {

	final := map[string]error{
		"400":             httpStatus(http.StatusBadRequest),
		"401":             httpStatus(http.StatusUnauthorized),
		"403":             httpStatus(http.StatusForbidden),
		"404":             httpStatus(http.StatusNotFound),
		"410":             httpStatus(http.StatusGone),
		"wrapped 404":     derp.Wrap(httpStatus(http.StatusNotFound), "test", "wrapped"),
		"derp not found":  derp.NotFound("test", "Document not found"),
		"HTML":            answeredWith(http.StatusOK, "text/html"),
		"no content type": answeredWith(http.StatusOK, ""),
		"wrapped HTML":    derp.Wrap(answeredWith(http.StatusOK, "text/html"), "test", "wrapped"),
	}

	for name, err := range final {
		result := reactionLoadResult(err)
		require.Equal(t, queue.ResultStatusSuccess, result.Status, name)
		require.NoError(t, result.Error, name)
	}
}

// TestReactionLoadResult_Retryable confirms that a failure the post's server may recover from is
// handed back to the queue, carrying the error that is reported if every retry fails.
func TestReactionLoadResult_Retryable(t *testing.T) {

	retryable := map[string]error{
		"500":             httpStatus(http.StatusInternalServerError),
		"502":             httpStatus(http.StatusBadGateway),
		"503":             httpStatus(http.StatusServiceUnavailable),
		"failure memo":    derp.BadGateway("ascache.Client.Load", "Document failed to load recently; not retrying yet"),
		"dns":             errors.New("dial tcp: lookup gone.example: no such host"),
		"tls":             errors.New("tls: handshake failure"),
		"internal":        derp.Internal("test", "Server exploded"),
		"wrapped timeout": derp.Wrap(errors.New("context deadline exceeded"), "test", "wrapped"),
	}

	for name, err := range retryable {
		result := reactionLoadResult(err)
		require.Equal(t, queue.ResultStatusError, result.Status, name)
		require.Equal(t, err, result.Error, name)
	}
}

// TestConsumer_Run_ClaimsReceiveReaction confirms that the name the inbox publishes is one the
// consumer claims, and that it enters the queue at the priority listed for it.
func TestConsumer_Run_ClaimsReceiveReaction(t *testing.T) {

	// The task has no hostname, so it stops in WithFactory, which only a claimed task reaches
	result := New(nil).Run(queue.Task{Name: service.TaskReceiveReaction, Arguments: mapof.NewAny()})
	require.Equal(t, queue.ResultStatusFailure, result.Status)

	task := queue.NewTask(service.TaskReceiveReaction, mapof.NewAny())
	require.NoError(t, New(nil).OnPublish(&task))
	require.Equal(t, 64, task.Priority)
}
