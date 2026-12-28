package ashash

import "github.com/EmissarySocial/hannibal/streams"

// ClientOption configures a Client at construction time.
type ClientOption func(*Client)

// WithStoredFragments makes the Client look for a document stored under the whole fragment id
// before it loads the base URL. The accept function decides whether a document found there is
// the answer, and lookupOptions are added to that one lookup.
func WithStoredFragments(accept func(streams.Document) bool, lookupOptions ...any) ClientOption {
	return func(client *Client) {
		client.acceptStored = accept
		client.storedOptions = lookupOptions
	}
}
