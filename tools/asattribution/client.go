package asattribution

import (
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
)

// Client is the streams.Client middleware.  It refuses every Load result whose first author is on
// another host, and passes Save and Delete through unchanged.
type Client struct {
	innerClient streams.Client
}

// New returns a Client that wraps the innerClient
func New(innerClient streams.Client) *Client {

	result := &Client{
		innerClient: innerClient,
	}

	result.innerClient.SetRootClient(result)
	return result
}

// SetRootClient forwards the top-level client to the inner client
func (client *Client) SetRootClient(rootClient streams.Client) {
	client.innerClient.SetRootClient(rootClient)
}

// Load fetches the document from the inner client, and returns it only if its first author is on
// its own host.
func (client *Client) Load(url string, options ...any) (streams.Document, error) {

	const location = "asattribution.Client.Load"

	// Forward the request to the inner client
	document, err := client.innerClient.Load(url, options...)

	if err != nil {
		return streams.NilDocument(), derp.Wrap(err, location, "Loading document from inner client", url)
	}

	// RULE: A host attributes a post only to its own actors
	if err := Require(url, document); err != nil {
		return streams.NilDocument(), derp.Wrap(err, location, "Validating document", url)
	}

	// Vouched for.
	return document, nil
}

// Save implements the streams.Client interface, and passes the document to the inner client
func (client *Client) Save(document streams.Document) error {
	return client.innerClient.Save(document)
}

// Delete implements the streams.Client interface, and passes the documentID to the inner client
func (client *Client) Delete(documentID string) error {
	return client.innerClient.Delete(documentID)
}
