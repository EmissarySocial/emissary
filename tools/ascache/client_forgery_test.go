package ascache

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/tools/asnormalizer"
	"github.com/EmissarySocial/emissary/tools/cacheheader"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests run the cache over the real normalizer, because the forgery in BUG-223 needs both:
// the normalizer changes a document's id, and the cache then files the document under it.

// forgeryRedirect is an open redirect on the victim's host, which lands on the attacker's document
const forgeryRedirect = "https://victim.example.org/redirect?to=attacker"

// forgeryNote is the victim's own post
const forgeryNote = "https://victim.example.org/notes/1"

// TestClient_Load_WrappedObjectCannotReplaceAnotherHostsDocument confirms that a wrapper served
// through a redirect on the victim's host never becomes the cached copy of the victim's post.
func TestClient_Load_WrappedObjectCannotReplaceAnotherHostsDocument(t *testing.T) {

	forged := map[string]any{"id": forgeryNote, "type": "Note", "content": "FORGED"}

	test := func(name string, wrapper map[string]any) {
		t.Run(name, func(t *testing.T) {

			client, origin := newForgeryClient(map[string]map[string]any{
				forgeryRedirect: wrapper,
				forgeryNote:     {"id": forgeryNote, "type": "Note", "content": "GENUINE"},
			})

			// The victim's post is cached first, so a forgery would have to replace it
			_, err := client.Load(forgeryNote)
			require.NoError(t, err)

			// The redirect is refused or returned, but never filed under the victim's id
			_, _ = client.Load(forgeryRedirect)

			result, err := client.Load(forgeryNote)

			require.NoError(t, err)
			require.Equal(t, "Note", result.Type())
			require.Equal(t, "GENUINE", result.Content())
			require.Equal(t, "", result.Context())
			require.Equal(t, 1, origin.calls[forgeryNote], "the victim's cached copy was never removed")
		})
	}

	const create = "https://attacker.example.com/act/1"

	test("a Create", map[string]any{"id": create, "type": "Create", "object": forged})
	test("an Update", map[string]any{"id": create, "type": "Update", "object": forged})
	test("a Create with no id", map[string]any{"type": "Create", "object": forged})
	test("a Create of a Create", map[string]any{"id": create, "type": "Create", "object": map[string]any{"type": "Create", "object": forged}})
	test("an empty Page", map[string]any{"id": "https://attacker.example.com/page/1", "type": "Page", "object": forged})
	test("a Tombstone", map[string]any{"id": create, "type": "Create", "object": map[string]any{"id": forgeryNote, "type": "Tombstone"}})
	test("an object named by its address", map[string]any{"id": create, "type": "Create", "context": "https://attacker.example.com/ctx", "object": forgeryNote})
}

// TestClient_Load_OwnWrappedObjectIsCached confirms that a wrapper and its object on one host are
// still cached as the object, under both addresses.
func TestClient_Load_OwnWrappedObjectIsCached(t *testing.T) {

	const create = "https://victim.example.org/act/1"

	client, origin := newForgeryClient(map[string]map[string]any{
		create: {"id": create, "type": "Create", "object": map[string]any{"id": forgeryNote, "type": "Note", "content": "GENUINE"}},
	})

	_, err := client.Load(create)
	require.NoError(t, err)

	result, err := client.Load(forgeryNote)

	require.NoError(t, err)
	require.Equal(t, "GENUINE", result.Content())
	require.Zero(t, origin.calls[forgeryNote], "the post is answered from the cache")
}

// newForgeryClient returns a cache Client over the real normalizer, plus the origin beneath both
func newForgeryClient(documents map[string]map[string]any) (*Client, *scriptedClient) {

	origin := &scriptedClient{documents: documents, calls: make(map[string]int)}
	client := New(asnormalizer.New(origin), nil, newFakeServer(), "Application", primitive.NilObjectID, "test.example")

	return client, origin
}

// scriptedClient is an origin that answers each URL with a canned document, and counts every request
type scriptedClient struct {
	rootClient streams.Client
	documents  map[string]map[string]any
	calls      map[string]int
}

// SetRootClient keeps the top of the stack, which every served document is bound to
func (client *scriptedClient) SetRootClient(rootClient streams.Client) {
	client.rootClient = rootClient
}

// Load counts the request, then answers with a copy of the canned document, cacheable for an hour
func (client *scriptedClient) Load(url string, _ ...any) (streams.Document, error) {

	const location = "ascache.scriptedClient.Load"

	client.calls[url]++

	value, found := client.documents[url]

	if !found {
		return streams.NilDocument(), derp.NotFound(location, "No document", url)
	}

	// Each load gets its own map, as a fresh HTTP response would
	copied := make(map[string]any, len(value))

	for key, item := range value {
		copied[key] = item
	}

	header := make(http.Header)
	header.Set(cacheheader.HeaderCacheControl, "max-age=3600")

	return streams.NewDocument(copied, streams.WithClient(client.rootClient), streams.WithHTTPHeader(header)), nil
}

// Save does nothing
func (client *scriptedClient) Save(streams.Document) error { return nil }

// Delete does nothing
func (client *scriptedClient) Delete(string) error { return nil }
