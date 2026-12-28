package asattribution

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// fakeInner is a streams.Client that returns a canned document, and records what passes through it
type fakeInner struct {
	document   streams.Document
	loadErr    error
	rootClient streams.Client
	saved      []streams.Document
	deleted    []string
}

// SetRootClient implements the streams.Client interface, recording the root client
func (fake *fakeInner) SetRootClient(rootClient streams.Client) {
	fake.rootClient = rootClient
}

// Load implements the streams.Client interface, returning this stub's canned document and error
func (fake *fakeInner) Load(url string, options ...any) (streams.Document, error) {
	return fake.document, fake.loadErr
}

// Save implements the streams.Client interface, recording each saved document
func (fake *fakeInner) Save(document streams.Document) error {
	fake.saved = append(fake.saved, document)
	return nil
}

// Delete implements the streams.Client interface, recording each deleted documentID
func (fake *fakeInner) Delete(documentID string) error {
	fake.deleted = append(fake.deleted, documentID)
	return nil
}

// TestClient_Load_ReturnsAVouchedDocumentUnchanged confirms that a document passes through as it arrived
func TestClient_Load_ReturnsAVouchedDocumentUnchanged(t *testing.T) {

	value := map[string]any{
		"id":           "https://a.example/notes/1",
		"type":         "Note",
		"attributedTo": "https://a.example/alice",
		"content":      "hello",
	}

	client := New(&fakeInner{document: streams.NewDocument(value)})
	document, err := client.Load("https://a.example/notes/1")

	require.NoError(t, err)
	require.Equal(t, value, map[string]any(document.Map()))
}

// TestClient_Load_RefusesAnotherHostsAuthor confirms that a refused document is not returned
func TestClient_Load_RefusesAnotherHostsAuthor(t *testing.T) {

	inner := &fakeInner{
		document: streams.NewDocument(map[string]any{
			"id":           "https://a.example/notes/1",
			"attributedTo": "https://b.example/bob",
			"content":      "FORGED",
		}),
	}

	document, err := New(inner).Load("https://a.example/notes/1")

	require.True(t, derp.IsForbidden(err))
	require.True(t, document.IsNil())
}

// TestClient_Load_UsesTheRequestedURLWhenThereIsNoID confirms which host stands in for a missing id
func TestClient_Load_UsesTheRequestedURLWhenThereIsNoID(t *testing.T) {

	inner := &fakeInner{
		document: streams.NewDocument(map[string]any{"attributedTo": "https://a.example/alice"}),
	}

	client := New(inner)

	_, err := client.Load("https://a.example/notes/1")
	require.NoError(t, err)

	_, err = client.Load("https://b.example/notes/1")
	require.True(t, derp.IsForbidden(err))
}

// TestClient_Load_KeepsTheInnerClientsError confirms that a failed load keeps its error code
func TestClient_Load_KeepsTheInnerClientsError(t *testing.T) {

	inner := &fakeInner{
		document: streams.NilDocument(),
		loadErr:  derp.NotFound("test", "nothing here"),
	}

	document, err := New(inner).Load("https://a.example/notes/1")

	require.True(t, derp.IsNotFound(err))
	require.True(t, document.IsNil())
}

// TestClient_SetRootClient confirms that the inner client hears about each root client
func TestClient_SetRootClient(t *testing.T) {

	inner := &fakeInner{}
	client := New(inner)

	require.Same(t, client, inner.rootClient, "a new Client is the root until something wraps it")

	outer := &fakeInner{}
	client.SetRootClient(outer)

	require.Same(t, outer, inner.rootClient)
}

// TestClient_SaveAndDelete confirms that both pass through to the inner client unchecked
func TestClient_SaveAndDelete(t *testing.T) {

	inner := &fakeInner{}
	client := New(inner)

	// NOTE: Save is not checked. Inbox content is bound to its sender before it is saved.
	document := streams.NewDocument(map[string]any{
		"id":           "https://a.example/notes/1",
		"attributedTo": "https://b.example/bob",
	})

	require.NoError(t, client.Save(document))
	require.NoError(t, client.Delete("https://a.example/notes/1"))

	require.Len(t, inner.saved, 1)
	require.Equal(t, "https://a.example/notes/1", inner.saved[0].ID())
	require.Equal(t, []string{"https://a.example/notes/1"}, inner.deleted)
}
