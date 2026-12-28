package service

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestHasThreadLinks confirms CrawlContext is started only for a post it could follow to its thread
func TestHasThreadLinks(t *testing.T) {

	tests := []struct {
		name     string
		document any
		expected bool
	}{
		{name: "a feed item", document: mapof.Any{"id": "https://feed.example/rss#abc", "type": "Article"}, expected: false},
		{name: "a context link", document: mapof.Any{"context": "https://social.example/contexts/1"}, expected: true},
		{name: "an embedded context", document: mapof.Any{"context": mapof.Any{"id": "https://social.example/contexts/1"}}, expected: true},
		{name: "a reply", document: mapof.Any{"inReplyTo": "https://social.example/note/1"}, expected: true},
		{name: "an embedded parent", document: mapof.Any{"inReplyTo": mapof.Any{"id": "https://social.example/note/1"}}, expected: true},
		{name: "a bare URL", document: "https://social.example/note/2", expected: true},
	}

	for _, test := range tests {
		require.Equal(t, test.expected, hasThreadLinks(streams.NewDocument(test.document)), test.name)
	}
}
