package ashash

import (
	"testing"

	"github.com/EmissarySocial/emissary/tools/secretcheck"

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
