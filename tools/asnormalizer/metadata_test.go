package asnormalizer

import (
	"encoding/json"
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

func TestHashedID(t *testing.T) {

	first := HashedID("https://example.com/notes/1")
	second := HashedID("https://example.com/notes/2")

	require.NotEmpty(t, first)
	require.NotEqual(t, first, second, "two documents must not share an element name")
	require.Equal(t, first, HashedID("https://example.com/notes/1"), "the same ID always hashes the same way")

	// The value is pinned, because cached rows and rendered pages both hold it
	require.Equal(t, "euhmr6t8thqcp", HashedID(""))
}

func TestStamp_Note(t *testing.T) {

	document := streams.NewDocument(map[string]any{
		vocab.PropertyID:   "https://example.com/notes/1",
		vocab.PropertyType: vocab.ObjectTypeNote,
	})

	Stamp(&document)

	require.Equal(t, HashedID("https://example.com/notes/1"), document.Metadata.HashedID)
	require.Equal(t, vocab.DocumentCategoryObject, document.Metadata.DocumentCategory)
	require.Empty(t, document.Metadata.RelationType)
	require.Empty(t, document.Metadata.RelationHref)
}

func TestStamp_Reply(t *testing.T) {

	document := streams.NewDocument(map[string]any{
		vocab.PropertyID:        "https://example.com/notes/2",
		vocab.PropertyType:      vocab.ObjectTypeNote,
		vocab.PropertyInReplyTo: "https://example.com/notes/1",
	})

	Stamp(&document)

	require.Equal(t, vocab.RelationTypeReply, document.Metadata.RelationType)
	require.Equal(t, "https://example.com/notes/1", document.Metadata.RelationHref)
	require.NotEqual(t, HashedID("https://example.com/notes/1"), document.Metadata.HashedID, "a reply is not named after its parent")
}

func TestStamp_Reactions(t *testing.T) {

	// BUG-230: a reaction is an activity, and no activity used to record what it responds to
	for _, activityType := range []string{vocab.ActivityTypeLike, vocab.ActivityTypeDislike, vocab.ActivityTypeAnnounce} {

		t.Run(activityType, func(t *testing.T) {

			document := streams.NewDocument(map[string]any{
				vocab.PropertyID:     "https://example.com/activities/1",
				vocab.PropertyType:   activityType,
				vocab.PropertyActor:  "https://example.com/@alice",
				vocab.PropertyObject: "https://example.com/notes/1",
			})

			Stamp(&document)

			require.Equal(t, activityType, document.Metadata.RelationType)
			require.Equal(t, "https://example.com/notes/1", document.Metadata.RelationHref)
			require.Equal(t, vocab.DocumentCategoryActivity, document.Metadata.DocumentCategory)
			require.Equal(t, HashedID("https://example.com/activities/1"), document.Metadata.HashedID)
		})
	}
}

func TestStamp_ReactionWithEmbeddedObject(t *testing.T) {

	document := streams.NewDocument(map[string]any{
		vocab.PropertyID:   "https://example.com/activities/1",
		vocab.PropertyType: vocab.ActivityTypeLike,
		vocab.PropertyObject: map[string]any{
			vocab.PropertyID:        "https://example.com/notes/2",
			vocab.PropertyType:      vocab.ObjectTypeNote,
			vocab.PropertyInReplyTo: "https://example.com/notes/1",
		},
	})

	Stamp(&document)

	require.Equal(t, vocab.ActivityTypeLike, document.Metadata.RelationType)
	require.Equal(t, "https://example.com/notes/2", document.Metadata.RelationHref, "a Like responds to its object, not to what its object replies to")
}

func TestStamp_ReactionWithoutObject(t *testing.T) {

	document := streams.NewDocument(map[string]any{
		vocab.PropertyID:   "https://example.com/activities/1",
		vocab.PropertyType: vocab.ActivityTypeLike,
	})

	require.NotPanics(t, func() { Stamp(&document) })
	require.Equal(t, vocab.ActivityTypeLike, document.Metadata.RelationType)
	require.Empty(t, document.Metadata.RelationHref)
}

func TestStamp_CreateOfReply(t *testing.T) {

	// The reply inside is cached and counted on its own, so the Create must not count again
	document := streams.NewDocument(map[string]any{
		vocab.PropertyID:   "https://example.com/activities/1",
		vocab.PropertyType: vocab.ActivityTypeCreate,
		vocab.PropertyObject: map[string]any{
			vocab.PropertyID:        "https://example.com/notes/2",
			vocab.PropertyType:      vocab.ObjectTypeNote,
			vocab.PropertyInReplyTo: "https://example.com/notes/1",
		},
	})

	Stamp(&document)

	require.Empty(t, document.Metadata.RelationType)
	require.Empty(t, document.Metadata.RelationHref)
}

func TestStamp_Actor(t *testing.T) {

	document := streams.NewDocument(map[string]any{
		vocab.PropertyID:   "https://example.com/@alice",
		vocab.PropertyType: vocab.ActorTypePerson,
	})

	Stamp(&document)

	require.Equal(t, vocab.DocumentCategoryActor, document.Metadata.DocumentCategory)
	require.Equal(t, HashedID("https://example.com/@alice"), document.Metadata.HashedID)
	require.Empty(t, document.Metadata.RelationType, "only an object records what it responds to")
}

func TestStamp_KeepsOtherMetadata(t *testing.T) {

	document := streams.NewDocument(map[string]any{
		vocab.PropertyID:   "https://example.com/notes/1",
		vocab.PropertyType: vocab.ObjectTypeNote,
	})
	document.Metadata.NoStore = true

	Stamp(&document)

	require.True(t, document.Metadata.NoStore, "Stamp writes only the fields it derives")
}

func TestStamp_EmptyDocument(t *testing.T) {

	// A document with no ID and no type must not panic
	document := streams.NilDocument()
	require.NotPanics(t, func() { Stamp(&document) })
}

// FuzzStamp confirms that, for any JSON document, Stamp does not panic, gives the same answer
// twice, and records a relation only for a reaction or for an object that replies.
func FuzzStamp(f *testing.F) {

	f.Add([]byte(`{"id":"https://example.com/notes/1","type":"Note"}`))
	f.Add([]byte(`{"id":"https://example.com/notes/2","type":"Note","inReplyTo":"https://example.com/notes/1"}`))
	f.Add([]byte(`{"id":"https://example.com/likes/1","type":"Like","actor":"https://example.com/@alice","object":"https://example.com/notes/1"}`))
	f.Add([]byte(`{"id":"https://example.com/likes/2","type":"Like","object":{"id":"https://example.com/notes/2","type":"Note","inReplyTo":"https://example.com/notes/1"}}`))
	f.Add([]byte(`{"type":"Dislike","object":["https://example.com/notes/1","https://example.com/notes/2"]}`))
	f.Add([]byte(`{"type":"Announce","object":{"type":"Like","object":{"type":"Announce","object":null}}}`))
	f.Add([]byte(`{"type":"Create","object":{"id":"https://example.com/notes/2","type":"Note","inReplyTo":"https://example.com/notes/1"}}`))
	f.Add([]byte(`{"type":["Like","Note"],"object":7,"inReplyTo":{"id":3}}`))
	f.Add([]byte(`{"type":"Note","inReplyTo":[null,{"href":"https://example.com/notes/1"},""]}`))
	f.Add([]byte(`{"id":{"id":["\u0000"]},"type":"Person","inReplyTo":"https://example.com/notes/1"}`))
	f.Add([]byte(`["https://example.com/notes/1",{"type":"Like"}]`))
	f.Add([]byte(`"https://example.com/notes/1"`))
	f.Add([]byte(`null`))
	f.Add([]byte(`-0.5e300`))
	f.Add([]byte("{\"type\":\"Like\",\"object\":\"\xff\xfe\"}"))

	f.Fuzz(func(t *testing.T, body []byte) {

		// Only JSON reaches Stamp, because every document is decoded before it is saved or loaded
		var value any

		if err := json.Unmarshal(body, &value); err != nil {
			t.Skip()
		}

		document := streams.NewDocument(value)
		document.Metadata.NoStore = true

		Stamp(&document)
		first := document.Metadata

		// The hashed ID and the category come from the document alone
		require.Equal(t, HashedID(document.ID()), first.HashedID)
		require.Equal(t, streams.DocumentCategory(document.Type()), first.DocumentCategory)
		require.True(t, first.NoStore, "Stamp writes only the fields it derives")

		switch first.RelationType {

		// A reaction names itself, even when its object has no ID
		case vocab.ActivityTypeLike, vocab.ActivityTypeDislike, vocab.ActivityTypeAnnounce:
			require.Equal(t, document.Type(), first.RelationType)

		// Only an object replies, and never to nothing
		case vocab.RelationTypeReply:
			require.True(t, document.IsObject(), "a %q was stamped as a reply", document.Type())
			require.True(t, document.InReplyTo().NotNil())

		// Everything else responds to nothing
		case "":
			require.Empty(t, first.RelationHref)

		default:
			t.Fatalf("unknown relation type %q", first.RelationType)
		}

		// Stamping again changes nothing
		Stamp(&document)
		require.Equal(t, first, document.Metadata)
	})
}

func TestStamp_Link(t *testing.T) {

	const article = "https://blog.example/articles/1"

	link := map[string]any{vocab.PropertyType: vocab.CoreTypeLink, vocab.PropertyHref: article}
	image := map[string]any{vocab.PropertyType: vocab.ObjectTypeImage, vocab.PropertyURL: "https://example.com/media/1.png"}

	tests := map[string]struct {
		attachment   any
		inReplyTo    string
		relationType string
		relationHref string
	}{
		"one Link":                      {attachment: link, relationType: RelationTypeLink, relationHref: article},
		"a Link after an image":         {attachment: []any{image, link}, relationType: RelationTypeLink, relationHref: article},
		"a normalized Link keeps a url": {attachment: map[string]any{vocab.PropertyType: vocab.CoreTypeLink, vocab.PropertyURL: article}, relationType: RelationTypeLink, relationHref: article},
		"an image is not a link":        {attachment: image},
		"a Link with no address":        {attachment: map[string]any{vocab.PropertyType: vocab.CoreTypeLink}},
		"a reply stays a reply":         {attachment: link, inReplyTo: "https://example.com/notes/1", relationType: vocab.RelationTypeReply, relationHref: "https://example.com/notes/1"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {

			object := map[string]any{
				vocab.PropertyID:         "https://example.com/notes/2",
				vocab.PropertyType:       vocab.ObjectTypeNote,
				vocab.PropertyAttachment: test.attachment,
			}

			if test.inReplyTo != "" {
				object[vocab.PropertyInReplyTo] = test.inReplyTo
			}

			document := streams.NewDocument(object)
			Stamp(&document)

			require.Equal(t, test.relationType, document.Metadata.RelationType)
			require.Equal(t, test.relationHref, document.Metadata.RelationHref)
		})
	}
}

func TestStamp_CreateOfLink(t *testing.T) {

	// The linking post is cached on its own, so the Create wrapping it links to nothing
	document := streams.NewDocument(map[string]any{
		vocab.PropertyID:   "https://example.com/activities/1",
		vocab.PropertyType: vocab.ActivityTypeCreate,
		vocab.PropertyObject: map[string]any{
			vocab.PropertyID:         "https://example.com/notes/2",
			vocab.PropertyType:       vocab.ObjectTypeNote,
			vocab.PropertyAttachment: map[string]any{vocab.PropertyType: vocab.CoreTypeLink, vocab.PropertyHref: "https://blog.example/articles/1"},
		},
	})

	Stamp(&document)

	require.Empty(t, document.Metadata.RelationType)
	require.Empty(t, document.Metadata.RelationHref)
}
