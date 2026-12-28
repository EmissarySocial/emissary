package service

import (
	"testing"

	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestStream_JSONLD_ContentWarning confirms a Sensitive Note's warning goes out as summary and sensitive
func TestStream_JSONLD_ContentWarning(t *testing.T) {
	streamService := newMentionStreamService()
	stream := newTagStream("The butler did it")
	stream.SocialRole = vocab.ObjectTypeNote
	stream.Summary = "Spoilers ahead"
	stream.Sensitive = true

	document := streamService.JSONLD(emptyTagSession{}, &stream)

	require.Equal(t, "Spoilers ahead", document[vocab.PropertySummary])
	require.Equal(t, true, document[propertySensitive])
	require.NotContains(t, document, vocab.PropertyName)
}

// TestStream_JSONLD_SensitiveWithoutWarning confirms a Sensitive Note with no warning text sends only the flag
func TestStream_JSONLD_SensitiveWithoutWarning(t *testing.T) {
	streamService := newMentionStreamService()
	stream := newTagStream("A photo of surgery")
	stream.SocialRole = vocab.ObjectTypeNote
	stream.Sensitive = true

	document := streamService.JSONLD(emptyTagSession{}, &stream)

	require.Equal(t, true, document[propertySensitive])
	require.NotContains(t, document, vocab.PropertySummary)
}

// TestStream_JSONLD_NoteTitle confirms a titled Note goes out with its title as its name, not as a warning
func TestStream_JSONLD_NoteTitle(t *testing.T) {
	streamService := newMentionStreamService()
	stream := newTagStream("")
	stream.SocialRole = vocab.ObjectTypeNote
	stream.Label = "Sunset over the bay"

	document := streamService.JSONLD(emptyTagSession{}, &stream)

	require.Equal(t, "Sunset over the bay", document[vocab.PropertyName])
	require.NotContains(t, document, vocab.PropertySummary)
	require.NotContains(t, document, propertySensitive)
}

// TestStream_JSONLD_NoteSummaryNotSent confirms a Note's ordinary summary is not sent, because Mastodon would show it as a warning
func TestStream_JSONLD_NoteSummaryNotSent(t *testing.T) {
	streamService := newMentionStreamService()
	stream := newTagStream("<p>Bring a chair.</p>")
	stream.SocialRole = vocab.ObjectTypeNote
	stream.Label = "Town Picnic"
	stream.Summary = "Shows on the calendar"

	document := streamService.JSONLD(emptyTagSession{}, &stream)

	require.Equal(t, "Town Picnic", document[vocab.PropertyName])
	require.NotContains(t, document, vocab.PropertySummary)
	require.NotContains(t, document, propertySensitive)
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

// TestStream_JSONLD_TitledPhotoIsEmailed confirms email followers hear of a photo with a title and no description
func TestStream_JSONLD_TitledPhotoIsEmailed(t *testing.T) {
	streamService := newMentionStreamService()
	stream := newTagStream("")
	stream.SocialRole = vocab.ObjectTypeNote
	stream.Label = "test"

	activity := mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeCreate,
		vocab.PropertyObject: streamService.JSONLD(emptyTagSession{}, &stream),
	}

	post, isPost := followerPost(activity)

	require.True(t, isPost)
	require.Equal(t, "test", post.Title)
}
