package ashash

import (
	"testing"

	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/EmissarySocial/hannibal/streams"

	"github.com/stretchr/testify/require"
)

// TestClient_WithoutHash_Success verifies that a URL with no hash loads the top-level document
func TestClient_WithoutHash_Success(t *testing.T) {

	client := New(testInnerClient{})

	result, err := client.Load("http://example.com/without-hash")
	require.Nil(t, err)
	require.Equal(t, "Without Hash", result.Name())
	require.Equal(t, "Ain't nobody got no hash", result.Summary())
}

// TestClient_WithoutHash_Fail verifies that a hash that the document does not contain returns an error
func TestClient_WithoutHash_Fail(t *testing.T) {

	client := New(testInnerClient{})

	result, err := client.Load("http://example.com/without-hash#but-hash-anyway")
	require.Error(t, err)
	require.True(t, result.IsNil())
	require.Equal(t, "", result.Name())
	require.Equal(t, "", result.Summary())
}

// TestClient_WithHash_Success1 verifies that loading a hash-bearing document without the hash returns the top-level document
func TestClient_WithHash_Success1(t *testing.T) {

	client := New(testInnerClient{})

	result, err := client.Load("http://example.com/with-hash")
	require.Nil(t, err)
	require.Equal(t, "With Hash", result.Name())
	require.Equal(t, "It's my hash and I can cry if I want to", result.Summary())
}

// TestClient_WithHash_Success2 verifies that a hash resolves to the matching sub-document
func TestClient_WithHash_Success2(t *testing.T) {

	client := New(testInnerClient{})

	result, err := client.Load("http://example.com/with-hash#hash")
	require.Nil(t, err)
	require.Equal(t, "Here's the Hash", result.Name())
	require.Equal(t, "Done somebody gots a hash, now.", result.Summary())
}

// TestClient_WithHash_Fail verifies that an unrecognized hash returns an error
func TestClient_WithHash_Fail(t *testing.T) {

	client := New(testInnerClient{})

	result, err := client.Load("http://example.com/with-hash#bad-hash")
	require.Error(t, err)
	require.True(t, result.IsNil())
	require.Equal(t, "", result.Name())
	require.Equal(t, "", result.Summary())
}

// TestClient_WithHash_ReferenceIsNotTheObject verifies that a hash resolves to the object that
// carries the ID, and never to a string elsewhere in the document that only refers to it
func TestClient_WithHash_ReferenceIsNotTheObject(t *testing.T) {

	client := New(testInnerClient{})

	// Map keys come in random order, so one pass would prove nothing
	for range 64 {
		result, err := client.Load("http://example.com/actor#key")
		require.NoError(t, err)
		require.True(t, result.IsMap())
		require.Equal(t, "The Key", result.Name())
	}

	// A hash that is only referred to, and never defined, is not found
	result, err := client.Load("http://example.com/actor#missing")
	require.Error(t, err)
	require.True(t, result.IsNil())

	// RULE: The error names the URL, and never carries the remote document
	secretcheck.RequireAbsent(t, err, "The Key")
}

// isMarked is the accept function of these tests: it trusts only a document with the test's mark.
func isMarked(document streams.Document) bool {
	return document.Get("mark").String() == "trusted"
}

// TestClient_StoredFragment_AcceptedDocumentIsReturned verifies that a document stored under its
// own fragment id is returned without loading the base URL
func TestClient_StoredFragment_AcceptedDocumentIsReturned(t *testing.T) {

	client := New(testInnerClient{}, WithStoredFragments(isMarked))

	result, err := client.Load("http://example.com/feed#item")
	require.NoError(t, err)
	require.Equal(t, "Stored Item", result.Name())
}

// TestClient_StoredFragment_UnacceptedDocumentIsIgnored verifies that a stored document the accept
// function refuses cannot stand in for a value inside the base document
func TestClient_StoredFragment_UnacceptedDocumentIsIgnored(t *testing.T) {

	// A document planted under an actor's key id must never be read as that actor's key
	client := New(testInnerClient{}, WithStoredFragments(isMarked))

	result, err := client.Load("http://example.com/actor#key")
	require.NoError(t, err)
	require.Equal(t, "The Key", result.Name(), "the key comes from the actor, not from the stored document")
}

// TestClient_StoredFragment_IDMustMatch verifies that a stored document under another id is ignored
func TestClient_StoredFragment_IDMustMatch(t *testing.T) {

	client := New(testInnerClient{}, WithStoredFragments(isMarked))

	result, err := client.Load("http://example.com/feed#wrong-id")
	require.Error(t, err)
	require.True(t, result.IsNil())
}

// TestClient_StoredFragment_OffByDefault verifies that a Client with no accept function never
// returns a stored fragment
func TestClient_StoredFragment_OffByDefault(t *testing.T) {

	for _, client := range []*Client{New(testInnerClient{}), New(testInnerClient{}, nil), New(testInnerClient{}, WithStoredFragments(nil))} {
		result, err := client.Load("http://example.com/feed#item")
		require.Error(t, err)
		require.True(t, result.IsNil())
	}
}

// TestClient_StoredFragment_MissFallsBackToTheBase verifies that a fragment with no stored document
// is still found inside the base document
func TestClient_StoredFragment_MissFallsBackToTheBase(t *testing.T) {

	client := New(testInnerClient{}, WithStoredFragments(isMarked))

	result, err := client.Load("http://example.com/with-hash#hash")
	require.NoError(t, err)
	require.Equal(t, "Here's the Hash", result.Name())
}

// TestClient_StoredFragment_LookupOptionsAreSpread verifies that the lookup passes the caller's
// options and the configured ones as separate values, with the configured ones last so they win
func TestClient_StoredFragment_LookupOptionsAreSpread(t *testing.T) {

	inner := &recordingClient{}
	client := New(inner, WithStoredFragments(isMarked, "configured"))

	_, _ = client.Load("http://example.com/feed#item", "caller") // only the recorded options matter here

	require.Equal(t, []any{"caller", "configured"}, inner.options["http://example.com/feed#item"], "the configured options come last")
	require.Equal(t, []any{"caller"}, inner.options["http://example.com/feed"], "the base load gets the caller's options alone")
}

// recordingClient records the options of each Load, and finds nothing.
type recordingClient struct {
	options map[string][]any
}

// SetRootClient implements the streams.Client interface. The stub ignores the root client.
func (client *recordingClient) SetRootClient(_ streams.Client) {}

// Load implements the streams.Client interface, and records the options it was given.
func (client *recordingClient) Load(url string, options ...any) (streams.Document, error) {

	if client.options == nil {
		client.options = map[string][]any{}
	}

	client.options[url] = options
	return streams.NilDocument(), nil
}

// Save implements the streams.Client interface. The stub discards all writes.
func (client *recordingClient) Save(_ streams.Document) error {
	return nil
}

// Delete implements the streams.Client interface. The stub discards all deletes.
func (client *recordingClient) Delete(_ string) error {
	return nil
}
