package asnormalizer

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// victimNote returns a Note that claims an id on victim.example.org, carrying forged text
func victimNote() map[string]any {
	return map[string]any{"id": "https://victim.example.org/notes/1", "type": "Note", "content": "FORGED"}
}

// TestObject_ForeignObjectBecomesReference confirms that a wrapper never takes the id, the text, or
// the type of an object on another host.
func TestObject_ForeignObjectBecomesReference(t *testing.T) {

	// BUG-223: the unwrapped id was checked by nobody, so it was cached as the victim's document
	test := func(name string, wrapper map[string]any, expectedID string) {
		t.Run(name, func(t *testing.T) {

			result := Object(nil, streams.NewDocument(wrapper))

			require.Equal(t, expectedID, result["id"])
			require.Equal(t, wrapper["type"], result["type"])
			require.Equal(t, "https://victim.example.org/notes/1", result["object"])
			require.NotContains(t, result, "content")
		})
	}

	const create = "https://attacker.example.com/act/1"

	test("a Create", map[string]any{"id": create, "type": "Create", "object": victimNote()}, create)
	test("an Update", map[string]any{"id": create, "type": "Update", "object": victimNote()}, create)
	test("a Create with no id", map[string]any{"type": "Create", "object": victimNote()}, "")
	test("a Create of a Create", map[string]any{"id": create, "type": "Create", "object": map[string]any{"type": "Create", "object": victimNote()}}, create)
	test("an empty Page", map[string]any{"id": "https://attacker.example.com/page/1", "type": "Page", "object": victimNote()}, "https://attacker.example.com/page/1")
	test("a Tombstone", map[string]any{"id": create, "type": "Create", "object": map[string]any{"id": "https://victim.example.org/notes/1", "type": "Tombstone"}}, create)
	test("a host that only begins with the victim's name", map[string]any{"id": "https://victim.example.org.attacker.example.com/1", "type": "Create", "object": victimNote()}, "https://victim.example.org.attacker.example.com/1")
}

// TestObject_OwnObjectIsUnwrapped confirms that a wrapper still becomes the object it carries when
// both are on one host.
func TestObject_OwnObjectIsUnwrapped(t *testing.T) {

	test := func(name string, wrapper map[string]any) {
		t.Run(name, func(t *testing.T) {

			result := Object(nil, streams.NewDocument(wrapper))

			require.Equal(t, "https://victim.example.org/notes/1", result["id"])
			require.Equal(t, "Note", result["type"])
			require.Equal(t, "FORGED", result["content"])
		})
	}

	test("a Create", map[string]any{"id": "https://victim.example.org/act/1", "type": "Create", "object": victimNote()})
	test("a Create on another port", map[string]any{"id": "http://victim.example.org:8080/act/1", "type": "Create", "object": victimNote()})
	test("an empty Page", map[string]any{"id": "https://victim.example.org/page/1", "type": "Page", "object": victimNote()})
	test("a Note that was never wrapped", victimNote())
}

// TestObject_ObjectWithNoIDIsUnwrapped confirms that an object claiming no id is still normalized,
// because it claims nobody's address.
func TestObject_ObjectWithNoIDIsUnwrapped(t *testing.T) {

	wrapper := streams.NewDocument(map[string]any{
		"id":     "https://attacker.example.com/act/1",
		"type":   "Create",
		"object": map[string]any{"type": "Note", "content": "hello"},
	})

	result := Object(nil, wrapper)

	require.Equal(t, "", result["id"])
	require.Equal(t, "hello", result["content"])
}

// TestIsForeignObject covers each way an object relates to its wrapper
func TestIsForeignObject(t *testing.T) {

	test := func(wrapperID string, objectID string, expected bool) {
		t.Helper()

		wrapper := streams.NewDocument(map[string]any{"id": wrapperID})
		object := streams.NewDocument(map[string]any{"id": objectID})

		require.Equal(t, expected, isForeignObject(wrapper, object), "%q wrapping %q", wrapperID, objectID)
	}

	test("https://a.example/1", "https://a.example/2", false)
	test("https://a.example/1", "https://A.EXAMPLE/2", false)
	test("https://a.example/1", "https://a.example/1", false)
	test("https://a.example/1", "", false)
	test("", "", false)
	test("urn:uuid:1", "urn:uuid:1", false)

	test("https://a.example/1", "https://b.example/2", true)
	test("https://a.example/1", "https://a.example.b.example/2", true)
	test("https://a.example/1", "urn:uuid:1", true)
	test("", "https://b.example/2", true)
	test("urn:uuid:1", "urn:uuid:2", true)
}

// TestRequireVouched covers the id rule and the author rule, each in every form the normalizer writes
func TestRequireVouched(t *testing.T) {

	test := func(name string, fetchedID string, normalized map[string]any, allowed bool) {
		t.Run(name, func(t *testing.T) {

			err := requireVouched(fetchedID, normalized)

			if allowed {
				require.NoError(t, err)
				return
			}

			require.True(t, derp.IsForbidden(err), "a refusal is Forbidden, so that the cache deletes nothing")
		})
	}

	const fetched = "https://a.example/act/1"
	author := func(id string) map[string]any { return map[string]any{"id": id, "name": "Alice"} }

	// The id rule
	test("the same id", fetched, map[string]any{"id": fetched}, true)
	test("another id on the same host", fetched, map[string]any{"id": "https://a.example/notes/1"}, true)
	test("no id at all", fetched, map[string]any{}, true)
	test("an id that is not a string reads as no id", fetched, map[string]any{"id": 7}, true)
	test("the same id with no host", "urn:uuid:1", map[string]any{"id": "urn:uuid:1"}, true)
	test("an id on another host", fetched, map[string]any{"id": "https://b.example/notes/1"}, false)
	test("an id where none was fetched", "", map[string]any{"id": "https://b.example/notes/1"}, false)

	// The author rule
	test("an author on the same host", fetched, map[string]any{"id": fetched, "attributedTo": "https://a.example/alice"}, true)
	test("an expanded author on the same host", fetched, map[string]any{"id": fetched, "attributedTo": author("https://a.example/alice")}, true)
	test("an author that could not be loaded", fetched, map[string]any{"id": fetched, "attributedTo": author("")}, true)
	test("an empty author", fetched, map[string]any{"id": fetched, "attributedTo": ""}, true)
	test("an author on another host", fetched, map[string]any{"id": fetched, "attributedTo": "https://b.example/bob"}, false)
	test("an expanded author on another host", fetched, map[string]any{"id": fetched, "attributedTo": author("https://b.example/bob")}, false)
	test("a list whose first author is on another host", fetched, map[string]any{"id": fetched, "attributedTo": []any{"https://b.example/bob"}}, false)
	test("an author of a document with no id uses the fetched id", fetched, map[string]any{"attributedTo": "https://a.example/alice"}, true)
	test("an author of a document that no host served", "", map[string]any{"attributedTo": "https://a.example/alice"}, false)
}

// TestClient_RefusesAuthorOnAnotherHost confirms that a post naming another host's actor as its
// author is refused, whether it names the actor directly or through a wrapper's actor.
func TestClient_RefusesAuthorOnAnotherHost(t *testing.T) {

	// Impersonation: the post would be shown under the victim's genuine name and picture
	const bob = "https://victim.example.org/users/bob"

	_, root, _ := newTestStack(map[string]map[string]any{
		bob:                                    testActor(bob),
		"https://attacker.example.com/notes/1": testNote("https://attacker.example.com/notes/1", bob),
		"https://attacker.example.com/act/2": {
			"id":     "https://attacker.example.com/act/2",
			"type":   "Create",
			"actor":  bob,
			"object": map[string]any{"id": "https://attacker.example.com/notes/2", "type": "Note", "content": "Hello"},
		},
		"https://victim.example.org/notes/3": testNote("https://victim.example.org/notes/3", bob),
	})

	for _, url := range []string{"https://attacker.example.com/notes/1", "https://attacker.example.com/act/2"} {
		result, err := root.Load(url)

		require.True(t, derp.IsForbidden(err), "loading %s", url)
		require.True(t, result.IsNil(), "loading %s", url)
	}

	// Bob's own host still speaks for Bob
	result, err := root.Load("https://victim.example.org/notes/3")

	require.NoError(t, err)
	require.Equal(t, bob, result.AttributedTo().ID())
	require.Equal(t, "Alice", result.AttributedTo().Name())
}

// TestClient_RefusesAuthorThatResolvesToAnotherHost confirms that the author checked is the actor
// that was loaded, not the address the post named.
func TestClient_RefusesAuthorThatResolvesToAnotherHost(t *testing.T) {

	const bob = "https://victim.example.org/users/bob"

	// The attacker's own address answers with Bob's actor, as a confirmed cross-host lookup does
	_, root, _ := newTestStack(map[string]map[string]any{
		"https://attacker.example.com/users/x": testActor(bob),
		"https://attacker.example.com/notes/1": testNote("https://attacker.example.com/notes/1", "https://attacker.example.com/users/x"),
	})

	_, err := root.Load("https://attacker.example.com/notes/1")

	require.True(t, derp.IsForbidden(err))
}

// TestClient_ForeignBareObjectBecomesReference confirms that a Create naming another host's post by
// its address returns a reference, and never that post under the wrapper's own details.
func TestClient_ForeignBareObjectBecomesReference(t *testing.T) {

	const create = "https://attacker.example.com/act/1"
	const note = "https://victim.example.org/notes/1"

	_, root, _ := newTestStack(map[string]map[string]any{
		create: {"id": create, "type": "Create", "context": "https://attacker.example.com/ctx", "object": note},
		note:   {"id": note, "type": "Note", "content": "GENUINE"},
	})

	result, err := root.Load(create)

	require.NoError(t, err)
	require.Equal(t, create, result.ID())
	require.Equal(t, "Create", result.Type())
	require.Equal(t, note, result.Object().ID())
	require.Equal(t, "", result.Context())
}
