package consumer

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
)

// countingClient is a streams.Client that loads nothing and counts every attempt
type countingClient struct {
	loads int
}

// SetRootClient implements the streams.Client interface. The stub ignores the root client.
func (client *countingClient) SetRootClient(streams.Client) {}

// Load implements the streams.Client interface, counting the attempt and failing it
func (client *countingClient) Load(uri string, _ ...any) (streams.Document, error) {
	client.loads++
	return streams.NilDocument(), derp.NotFound("countingClient.Load", "No documents", uri)
}

// Save implements the streams.Client interface. The stub discards all writes.
func (client *countingClient) Save(streams.Document) error { return nil }

// Delete implements the streams.Client interface. The stub discards all deletes.
func (client *countingClient) Delete(string) error { return nil }

// TestRepliesAreEmpty confirms which replies count as certainly empty, and that deciding loads nothing
func TestRepliesAreEmpty(t *testing.T) {

	tests := []struct {
		name     string
		document any
		expected bool
	}{
		{name: "no replies", document: mapof.Any{"id": "https://feed.example/#1"}, expected: true},
		{name: "a link to the replies", document: mapof.Any{"replies": "https://social.example/note/1/replies"}, expected: false},
		{name: "a count of zero", document: mapof.Any{"replies": mapof.Any{"type": "Collection", "totalItems": 0}}, expected: true},
		{name: "a count of three", document: mapof.Any{"replies": mapof.Any{"type": "Collection", "totalItems": 3}}, expected: false},
		{name: "embedded items", document: mapof.Any{"replies": mapof.Any{"type": "Collection", "items": sliceof.Any{"https://social.example/note/2"}}}, expected: false},
		{name: "embedded ordered items", document: mapof.Any{"replies": mapof.Any{"type": "OrderedCollection", "orderedItems": sliceof.Any{"https://social.example/note/2"}}}, expected: false},
		{name: "an empty list of items", document: mapof.Any{"replies": mapof.Any{"type": "Collection", "items": sliceof.Any{}}}, expected: true},
		{name: "a link to the first page", document: mapof.Any{"replies": mapof.Any{"type": "Collection", "first": "https://social.example/note/1/replies?page=1"}}, expected: false},
		{
			// Mastodon's shape: an empty first page that links to the replies from other accounts
			name: "an empty first page with a next page",
			document: mapof.Any{"replies": mapof.Any{"type": "Collection", "first": mapof.Any{
				"type": "CollectionPage", "items": sliceof.Any{}, "next": "https://social.example/note/1/replies?page=2",
			}}},
			expected: false,
		},
		{name: "an empty last page", document: mapof.Any{"replies": mapof.Any{"type": "Collection", "first": mapof.Any{"type": "CollectionPage", "items": sliceof.Any{}}}}, expected: true},
		{name: "a first page with items", document: mapof.Any{"replies": mapof.Any{"type": "Collection", "first": mapof.Any{"type": "CollectionPage", "items": sliceof.Any{"https://social.example/note/2"}}}}, expected: false},
		{name: "a bare URL", document: "https://social.example/note/1", expected: false},
		{name: "a list of replies", document: mapof.Any{"replies": sliceof.Any{"https://social.example/note/2"}}, expected: false},
	}

	for _, test := range tests {
		client := &countingClient{}
		document := streams.NewDocument(test.document, streams.WithClient(client))

		require.Equal(t, test.expected, repliesAreEmpty(document), test.name)
		require.Zero(t, client.loads, "%s: deciding must load nothing", test.name)
	}
}
