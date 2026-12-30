package activitypub_user

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestInboxCanDeferObject confirms that only a post on another server can be accepted without
// being loaded, because a post on this server that will not load is this server's own failure.
func TestInboxCanDeferObject(t *testing.T) {

	const host = "https://social.example.com"

	// Posts on other servers, including the short links that answer with a web page
	for _, objectID := range []string{
		"https://nham.co.uk/?p=295557",
		"https://rss.friend.camp/m/45a20ba1",
		"http://social.example.com.evil.example/notes/1",
		"https://other.example.com/@social.example.com/1",
	} {
		require.True(t, inbox_CanDeferObject(host, objectID), objectID)
	}

	// Posts on this server, and activities that name no post at all
	for _, objectID := range []string{
		"",
		"https://social.example.com/6543210/notes/1",
		"https://social.example.com/@alice/pub/outbox/1",
	} {
		require.False(t, inbox_CanDeferObject(host, objectID), objectID)
	}
}

// TestInboxObjectID confirms that an inbox row keeps the id of its activity's object, whether the
// object was embedded, loaded from its URL, or could not be loaded at all.
func TestInboxObjectID(t *testing.T) {

	const noteURL = "https://remote.example.com/notes/1"
	const missingURL = "https://nham.co.uk/?p=295557"

	client := &createTestClient{documents: map[string]mapof.Any{
		noteURL: {vocab.PropertyID: noteURL, vocab.PropertyType: vocab.ObjectTypeNote},
	}}

	announce := func(object any) streams.Document {
		return streams.NewDocument(mapof.Any{
			vocab.PropertyID:     "https://social.example.com/activities/1",
			vocab.PropertyType:   vocab.ActivityTypeAnnounce,
			vocab.PropertyActor:  "https://social.example.com/@sender",
			vocab.PropertyObject: object,
		}, streams.WithClient(client))
	}

	// An object that loads reports its own id
	loaded := announce(noteURL)
	require.Equal(t, noteURL, inbox_ObjectID(loaded, loaded.Object().LoadLink()))

	// An embedded object reports its own id
	embedded := announce(mapof.Any{vocab.PropertyID: noteURL, vocab.PropertyType: vocab.ObjectTypeNote})
	require.Equal(t, noteURL, inbox_ObjectID(embedded, embedded.Object().LoadLink()))

	// RULE: An object that cannot be loaded keeps the id the activity names
	missing := announce(missingURL)
	object := missing.Object().LoadLink()
	require.Empty(t, object.ID(), "the failed load returns an empty document")
	require.Equal(t, missingURL, inbox_ObjectID(missing, object))

	// An activity with no object has no id to keep
	empty := announce(nil)
	require.Empty(t, inbox_ObjectID(empty, empty.Object().LoadLink()))
}
