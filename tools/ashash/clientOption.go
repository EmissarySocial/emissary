package ashash

import "github.com/EmissarySocial/hannibal/streams"

// ClientOption configures a Client at construction time.
type ClientOption func(*Client)

// WithStoredFragments makes the Client look for a document stored under the whole fragment id, and
// that the accept function allows, before it loads the base URL.  lookupOptions apply to that lookup.
func WithStoredFragments(accept func(streams.Document) bool, lookupOptions ...any) ClientOption {
	return func(client *Client) {
		client.acceptStored = accept
		client.storedOptions = lookupOptions
	}
}
