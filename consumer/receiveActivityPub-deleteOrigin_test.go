package consumer

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// originClient is a streams.Client whose every Load returns one fixed answer
type originClient struct {
	streams.Client
	document streams.Document
	err      error
}

// Load returns the client's fixed answer
func (client originClient) Load(string, ...any) (streams.Document, error) {
	return client.document, client.err
}

// originAnswered returns the error a Load returns when the origin answers with the provided status
func originAnswered(status int) error {
	response := derp.HTTPError{Response: derp.HTTPResponseReport{StatusCode: status}}
	return derp.Wrap(response, "consumer.originAnswered", "Loading document", derp.WithCode(status))
}

// TestIsGoneAtOrigin verifies how each answer from an origin is read, for an account and for a post
func TestIsGoneAtOrigin(t *testing.T) {

	const location = "consumer.TestIsGoneAtOrigin"

	live := streams.NewDocument(mapof.Any{"id": "https://remote.social/notes/1", "type": vocab.ObjectTypeNote})
	tombstone := streams.NewDocument(mapof.Any{"id": "https://remote.social/notes/1", "type": vocab.ObjectTypeTombstone})

	tests := []struct {
		name            string
		client          originClient
		forbiddenIsGone bool
		expectGone      bool
		expectRetry     bool
	}{
		{name: "a live document is not gone", client: originClient{document: live}},
		{name: "a Tombstone is gone", client: originClient{document: tombstone}, expectGone: true},
		{name: "a 404 is gone", client: originClient{err: originAnswered(http.StatusNotFound)}, expectGone: true},
		{name: "a 410 is gone", client: originClient{err: originAnswered(http.StatusGone)}, expectGone: true},
		{name: "a 403 is gone for an account", client: originClient{err: originAnswered(http.StatusForbidden)}, forbiddenIsGone: true, expectGone: true},
		{name: "a 403 is not gone for a post", client: originClient{err: originAnswered(http.StatusForbidden)}},
		{name: "a 401 is a refusal, not a deletion", client: originClient{err: originAnswered(http.StatusUnauthorized)}},
		{name: "a web page is not a deletion", client: originClient{err: originAnswered(http.StatusOK)}},
		{name: "a 429 is retried", client: originClient{err: derp.TooManyRequests(location, "Slow down")}, expectRetry: true},
		{name: "a 500 is retried", client: originClient{err: originAnswered(http.StatusInternalServerError)}, expectRetry: true},
		{name: "a transport failure is retried", client: originClient{err: derp.Internal(location, "Connection refused")}, expectRetry: true},
		{name: "a local refusal of a private address is not a deletion", client: originClient{err: derp.Forbidden(location, "Blocked connection to non-public address")}, forbiddenIsGone: true},
		{name: "a 404 made here is not a deletion", client: originClient{err: derp.NotFound(location, "Hash value not found in document")}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {

			gone, err := isGoneAtOrigin(test.client, "https://remote.social/notes/1", test.forbiddenIsGone)

			require.Equal(t, test.expectGone, gone)
			require.Equal(t, test.expectRetry, err != nil, err)
		})
	}
}

// TestOriginRetryResult verifies that a throttled origin waits, a failing one is retried, and the
// final attempt ends quietly
func TestOriginRetryResult(t *testing.T) {

	const location = "consumer.TestOriginRetryResult"

	require.Equal(t, queue.ResultStatusRequeue, originRetryResult(derp.TooManyRequests(location, "Slow down"), true).Status)
	require.Equal(t, queue.ResultStatusError, originRetryResult(derp.Internal(location, "Oops"), false).Status)
	require.Equal(t, queue.ResultStatusSuccess, originRetryResult(derp.Internal(location, "Oops"), true).Status)
}

// TestIsFinalAttempt verifies that the attempt the queue will not retry is the final one
func TestIsFinalAttempt(t *testing.T) {
	require.False(t, isFinalAttempt(queue.Task{RetryCount: 0, RetryMax: 8}))
	require.False(t, isFinalAttempt(queue.Task{RetryCount: 7, RetryMax: 8}))
	require.True(t, isFinalAttempt(queue.Task{RetryCount: 8, RetryMax: 8}))
}

// TestDocumentAuthors verifies that every author a document names is read, with its actor, and
// that nothing is fetched to read them
func TestDocumentAuthors(t *testing.T) {

	document := streams.NewDocument(mapof.Any{
		"id":           "https://remote.social/notes/1",
		"attributedTo": []any{"https://remote.social/users/alice", mapof.Any{"id": "https://remote.social/users/bob"}},
		"actor":        "https://remote.social/users/carol",
	})

	require.Equal(t, []string{
		"https://remote.social/users/alice",
		"https://remote.social/users/bob",
		"https://remote.social/users/carol",
	}, []string(documentAuthors(document)))

	require.Empty(t, documentAuthors(streams.NewDocument(mapof.Any{"id": "https://remote.social/notes/1"})))
}

// TestConsumer_Run_ClaimsDeleteTasks confirms that the names the inbox publishes are ones the
// consumer claims, and that each enters the queue at the priority listed for it
func TestConsumer_Run_ClaimsDeleteTasks(t *testing.T) {

	tests := map[string]int{
		service.TaskReceiveDeleteAccount: 512,
		service.TaskReceiveDeleteObject:  64,
	}

	for name, priority := range tests {

		// The task has no hostname, so it stops in WithFactory, which only a claimed task reaches
		result := New(nil).Run(queue.Task{Name: name, Arguments: mapof.NewAny()})
		require.Equal(t, queue.ResultStatusFailure, result.Status, name)

		task := queue.NewTask(name, mapof.NewAny())
		require.NoError(t, New(nil).OnPublish(&task))
		require.Equal(t, priority, task.Priority, name)
	}
}
