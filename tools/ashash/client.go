package ashash

import (
	"slices"
	"strings"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
	"github.com/benpate/uri"
)

// Client is a streams.Client wrapper that searches for hash values in a document.
type Client struct {
	innerClient   streams.Client
	acceptStored  func(streams.Document) bool // decides whether a document stored under a fragment id is the answer
	storedOptions []any                       // options added to the lookup of a stored fragment
}

// New creates a fully initialized Client object
func New(innerClient streams.Client, options ...ClientOption) *Client {

	result := &Client{
		innerClient: innerClient,
	}

	for _, option := range options {
		if option != nil {
			option(result)
		}
	}

	result.innerClient.SetRootClient(result)
	return result
}

// SetRootClient implements the streams.Client interface, and passes the root client down the chain
func (client *Client) SetRootClient(rootClient streams.Client) {
	if client.innerClient != nil {
		client.innerClient.SetRootClient(rootClient)
	}
}

// Load retrieves a document from the underlying innerClient, then searches for hash values
// inside it (if required)
func (client *Client) Load(id string, options ...any) (streams.Document, error) {

	const location = "ashash.Client.Load"

	if uri.IsValidURL(id) {

		// If we can find a "hash" in the URL, then run this middleware
		if baseURL, hash, found := strings.Cut(id, "#"); found {

			// Some documents are stored under a fragment id of their own, and are not inside the base
			if stored, ok := client.storedFragment(id, options); ok {
				return stored, nil
			}

			// Otherwise, try to load the baseURL and find the hash inside that document
			result, err := client.innerClient.Load(baseURL, options...)

			if err != nil {
				return result, derp.Wrap(err, location, "Loading base URL", baseURL)
			}

			// Search all properties at the top level of the document (not recursive)
			// and scan through arrays (if present) looking for an ID that matches the original URL (base + hash)
			for _, key := range result.MapKeys() {
				for property := range result.Get(key).Range() {

					// RULE: Only an object.  A string that equals the URL is a reference to the
					// thing being looked for, and map keys come in random order.
					if property.IsMap() && (property.ID() == id) {
						return property, nil
					}
				}
			}

			// Inner hashed ID not found.
			return streams.NilDocument(), derp.NotFound(location, "Hash value not found in document", baseURL, hash)
		}
	}

	result, err := client.innerClient.Load(id, options...)

	if err != nil {
		return result, derp.Wrap(err, location, "Loading document", id)
	}

	return result, nil
}

// storedFragment returns TRUE with the document stored under a fragment id, when the Client is
// configured to look for one and accepts what it finds.
func (client *Client) storedFragment(id string, options []any) (streams.Document, bool) {

	// RULE: Without an accept function, no stored document is trusted
	if client.acceptStored == nil {
		return streams.NilDocument(), false
	}

	// The spread is important: passing the slice as one value drops every option in it
	lookupOptions := slices.Concat(options, client.storedOptions)
	stored, err := client.innerClient.Load(id, lookupOptions...)

	if err != nil {
		return streams.NilDocument(), false
	}

	// RULE: The id must be the one asked for, and the accept function has the last word
	if stored.IsNil() || (stored.ID() != id) || !client.acceptStored(stored) {
		return streams.NilDocument(), false
	}

	return stored, true
}

// Save implements the streams.Client interface, and passes the document to the innerClient
func (client *Client) Save(document streams.Document) error {
	return client.innerClient.Save(document)
}

// Delete implements the streams.Client interface, and passes the documentID to the innerClient
func (client *Client) Delete(documentID string) error {
	return client.innerClient.Delete(documentID)
}
