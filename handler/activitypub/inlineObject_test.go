package activitypub

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// The addresses that these tests share. Bob and Carol have accounts on one server.
const (
	inlineTestBob   = "https://remote.social/users/bob"
	inlineTestCarol = "https://remote.social/users/carol"
	inlineTestNote  = "https://remote.social/notes/1"
)

// inlineTestDocument returns a Document that fails the test if anything reads it over the network
func inlineTestDocument(t *testing.T, value any) streams.Document {
	return streams.NewDocument(value, streams.WithClient(inlineTestClient{t: t}))
}

// TestCanCacheObject confirms that only a post that the activity's actor wrote is cached as it arrived
func TestCanCacheObject(t *testing.T) {

	// test checks the object of a Create that Bob sent
	test := func(name string, object any, expected bool) {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, CanCacheObject(inlineTestDocument(t, mapof.Any{
				vocab.PropertyType:   vocab.ActivityTypeCreate,
				vocab.PropertyActor:  inlineTestBob,
				vocab.PropertyObject: object,
			})))
		})
	}

	// note returns a post with the provided id and authors
	note := func(id any, attributedTo any) mapof.Any {
		return mapof.Any{
			vocab.PropertyID:           id,
			vocab.PropertyType:         vocab.ObjectTypeNote,
			vocab.PropertyAttributedTo: attributedTo,
			vocab.PropertyTo:           []any{inlineTestBob + "/followers"},
		}
	}

	embeddedBob := mapof.Any{vocab.PropertyID: inlineTestBob, vocab.PropertyType: vocab.ActorTypePerson}

	test("the actor's own post", note(inlineTestNote, inlineTestBob), true)
	test("the actor in a list", note(inlineTestNote, []any{inlineTestBob}), true)
	test("the actor as an embedded object", note(inlineTestNote, embeddedBob), true)
	test("the actor before a second author", note(inlineTestNote, []any{inlineTestBob, inlineTestCarol}), true)

	test("no author", note(inlineTestNote, nil), false)
	test("an empty list of authors", note(inlineTestNote, []any{}), false)
	test("another author", note(inlineTestNote, inlineTestCarol), false)
	test("another author before the actor", note(inlineTestNote, []any{inlineTestCarol, inlineTestBob}), false)
	test("an id on another host", note("https://victim.social/notes/1", inlineTestBob), false)
	test("no id", note(nil, inlineTestBob), false)
	test("a urn", note("urn:uuid:550e8400-e29b-41d4-a716-446655440000", inlineTestBob), false)
	test("an id that is not a string", note(42, inlineTestBob), false)

	test("no object", nil, false)
	test("a bare URL", inlineTestNote, false)
	test("a list of objects", []any{note(inlineTestNote, inlineTestBob), note(inlineTestNote, inlineTestBob)}, false)

	test("the actor's own document", mapof.Any{vocab.PropertyID: inlineTestBob, vocab.PropertyType: vocab.ActorTypePerson, vocab.PropertyAttributedTo: inlineTestBob}, false)

	keyed := note(inlineTestCarol, inlineTestBob)
	keyed[vocab.PropertyTag] = []any{mapof.Any{vocab.PropertyID: inlineTestCarol + "#main-key", vocab.PropertyPublicKeyPEM: "PEM"}}
	test("a post with another actor's key", keyed, false)
}

// TestCanCacheObject_NoActor confirms that an activity with no actor vouches for nothing
func TestCanCacheObject_NoActor(t *testing.T) {
	require.False(t, CanCacheObject(streams.NilDocument()))
	require.False(t, CanCacheObject(inlineTestDocument(t, mapof.Any{vocab.PropertyObject: mapof.Any{vocab.PropertyID: inlineTestNote}})))
}

// TestIsIdentity confirms that an actor or a key is recognized in every shape that a reader accepts
func TestIsIdentity(t *testing.T) {

	test := func(name string, document any, expected bool) {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, IsIdentity(inlineTestDocument(t, document)))
		})
	}

	// note returns a post at Carol's address, with one more property
	note := func(property string, value any) mapof.Any {
		return mapof.Any{vocab.PropertyID: inlineTestCarol, vocab.PropertyType: vocab.ObjectTypeNote, property: value}
	}

	key := mapof.Any{vocab.PropertyID: inlineTestCarol + "#main-key", vocab.PropertyPublicKeyPEM: "PEM"}

	for _, actorType := range []string{vocab.ActorTypeApplication, vocab.ActorTypeGroup, vocab.ActorTypeOrganization, vocab.ActorTypePerson, vocab.ActorTypeService} {
		test("type "+actorType, mapof.Any{vocab.PropertyType: actorType}, true)
	}

	test("an actor type second in a list", mapof.Any{vocab.PropertyType: []any{vocab.ObjectTypeNote, vocab.ActorTypePerson}}, true)
	test("an actor type in @type", mapof.Any{vocab.PropertyType_Alternate: vocab.ActorTypePerson}, true)

	for _, name := range identityProperties() {
		test("property "+name, note(name, "https://remote.social/value"), true)
	}

	test("a standalone key", key, true)
	test("a key among the tags", note(vocab.PropertyTag, []any{"https://remote.social/tags/one", key}), true)
	test("a key under a name of its own", note("anything", key), true)
	test("a key inside a fragment", note(vocab.PropertyTag, mapof.Any{vocab.PropertyID: inlineTestCarol + "#main-key", vocab.PropertyPublicKey: key}), true)

	test("a plain note", note(vocab.PropertyContent, "Hello"), false)
	test("a note with a hashtag", note(vocab.PropertyTag, []any{mapof.Any{vocab.PropertyID: inlineTestCarol + "#tag", vocab.PropertyType: "Hashtag"}}), false)
	test("a note that embeds its author, key and all", note(vocab.PropertyAttributedTo, mapof.Any{vocab.PropertyID: inlineTestBob, vocab.PropertyType: vocab.ActorTypePerson, vocab.PropertyPublicKey: key}), false)
	test("an empty document", mapof.Any{}, false)
	test("a bare URL", inlineTestCarol, false)
	test("nil", nil, false)
}

// TestIsForgedIdentity confirms that an Update may carry an actor, and that no activity may be one
func TestIsForgedIdentity(t *testing.T) {

	test := func(name string, activityType string, properties mapof.Any, expected bool) {
		t.Run(name, func(t *testing.T) {
			value := mapof.Any{vocab.PropertyID: inlineTestCarol, vocab.PropertyType: activityType, vocab.PropertyActor: inlineTestBob}

			for name, property := range properties {
				value[name] = property
			}

			require.Equal(t, expected, IsForgedIdentity(inlineTestDocument(t, value)))
		})
	}

	keyed := mapof.Any{vocab.PropertyPublicKey: mapof.Any{vocab.PropertyID: inlineTestCarol + "#main-key", vocab.PropertyPublicKeyPEM: "PEM"}}

	test("a Like with a key", vocab.ActivityTypeLike, keyed, true)
	test("an Announce with a key", vocab.ActivityTypeAnnounce, keyed, true)
	test("a Like with an inbox", vocab.ActivityTypeLike, mapof.Any{vocab.PropertyInbox: inlineTestBob + "/inbox"}, true)
	test("a plain Like", vocab.ActivityTypeLike, mapof.Any{vocab.PropertyObject: inlineTestNote}, false)
	test("a Like by an embedded actor", vocab.ActivityTypeLike, mapof.Any{vocab.PropertyActor: mapof.Any{vocab.PropertyID: inlineTestBob, vocab.PropertyPublicKey: keyed[vocab.PropertyPublicKey]}}, false)
	test("an Update of an actor whose id is a fragment", vocab.ActivityTypeUpdate, mapof.Any{vocab.PropertyObject: mapof.Any{vocab.PropertyID: "https://remote.social/#me", vocab.PropertyType: vocab.ActorTypePerson, vocab.PropertyPublicKey: keyed[vocab.PropertyPublicKey]}}, false)
}

// inlineTestClient is a streams.Client that fails the test when it is asked for a document
type inlineTestClient struct {
	t *testing.T
}

// SetRootClient implements the streams.Client interface
func (client inlineTestClient) SetRootClient(streams.Client) {}

// Load implements the streams.Client interface, and fails the test
func (client inlineTestClient) Load(url string, _ ...any) (streams.Document, error) {
	client.t.Errorf("nothing may be fetched, but %q was", url)
	return streams.NilDocument(), nil
}

// Save implements the streams.Client interface
func (client inlineTestClient) Save(streams.Document) error { return nil }

// Delete implements the streams.Client interface
func (client inlineTestClient) Delete(string) error { return nil }
