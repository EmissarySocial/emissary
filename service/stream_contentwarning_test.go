package service

import (
	"testing"

	"github.com/benpate/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestStream_JSONLD_ContentWarning confirms a Note's warning goes out as summary and sensitive, not as a title
func TestStream_JSONLD_ContentWarning(t *testing.T) {
	streamService := newMentionStreamService()
	stream := newTagStream("The butler did it")
	stream.SocialRole = vocab.ObjectTypeNote
	stream.Label = "Spoilers ahead"

	document := streamService.JSONLD(emptyTagSession{}, &stream)

	require.Equal(t, "Spoilers ahead", document[vocab.PropertySummary])
	require.Equal(t, true, document[propertySensitive])
	require.NotContains(t, document, vocab.PropertyName)
}

// TestStream_JSONLD_ArticleTitle confirms an Article's Label still goes out as its name, with no warning
func TestStream_JSONLD_ArticleTitle(t *testing.T) {
	streamService := newMentionStreamService()
	stream := newTagStream("<p>We went to the sea.</p>")
	stream.SocialRole = vocab.ObjectTypeArticle
	stream.Label = "My Holiday"

	document := streamService.JSONLD(emptyTagSession{}, &stream)

	require.Equal(t, "My Holiday", document[vocab.PropertyName])
	require.NotContains(t, document, vocab.PropertySummary)
	require.NotContains(t, document, propertySensitive)
}

// TestStream_JSONLD_NoContentWarning confirms a Note without a warning is not marked sensitive
func TestStream_JSONLD_NoContentWarning(t *testing.T) {
	streamService := newMentionStreamService()
	stream := newTagStream("Just a regular post")
	stream.SocialRole = vocab.ObjectTypeNote

	document := streamService.JSONLD(emptyTagSession{}, &stream)

	require.NotContains(t, document, vocab.PropertySummary)
	require.NotContains(t, document, propertySensitive)
	require.NotContains(t, document, vocab.PropertyName)
}
