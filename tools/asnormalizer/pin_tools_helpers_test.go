package asnormalizer

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
)

// toolsClient is an in-memory streams.Client that serves canned documents and records every load
type toolsClient struct {
	mutex     sync.Mutex
	documents map[string]map[string]any
	loaded    []string
}

// toolsNewClient returns a toolsClient that serves the given documents and answers NotFound for the rest
func toolsNewClient(documents map[string]map[string]any) *toolsClient {
	return &toolsClient{documents: documents}
}

// Load records the URL, then returns the canned document or a NotFound error
func (client *toolsClient) Load(url string, _ ...any) (streams.Document, error) {
	client.mutex.Lock()
	defer client.mutex.Unlock()

	client.loaded = append(client.loaded, url)

	if value, found := client.documents[url]; found {
		return streams.NewDocument(value), nil
	}

	return streams.NilDocument(), derp.NotFound("asnormalizer.toolsClient.Load", "No document", url)
}

// Save implements streams.Client and stores nothing
func (client *toolsClient) Save(streams.Document) error {
	return nil
}

// Delete implements streams.Client and removes nothing
func (client *toolsClient) Delete(string) error {
	return nil
}

// toolsEmptyImage is what Image returns for a missing image
func toolsEmptyImage() map[string]any {
	return map[string]any{"href": "", "height": 0, "width": 0, "mediaType": "", "summary": ""}
}

// toolsParseJSON decodes fuzz input into a document, and skips input that is not JSON
func toolsParseJSON(t *testing.T, input string) streams.Document {
	t.Helper()

	var value any

	if err := json.Unmarshal([]byte(input), &value); err != nil {
		t.Skip("not JSON")
	}

	return streams.NewDocument(value)
}

// SetRootClient implements streams.Client and keeps nothing
func (client *toolsClient) SetRootClient(streams.Client) {}
