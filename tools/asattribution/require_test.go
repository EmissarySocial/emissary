package asattribution

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// noLoadClient is a streams.Client that fails the test if anything loads through it
type noLoadClient struct {
	t *testing.T
}

// SetRootClient implements the streams.Client interface.  The stub ignores the root client.
func (client noLoadClient) SetRootClient(streams.Client) {}

// Load implements the streams.Client interface, and fails the test
func (client noLoadClient) Load(url string, options ...any) (streams.Document, error) {
	client.t.Errorf("Require must not load anything, but it loaded %q", url)
	return streams.NilDocument(), derp.Internal("asattribution.noLoadClient.Load", "Unexpected load")
}

// Save implements the streams.Client interface, and does nothing
func (client noLoadClient) Save(streams.Document) error { return nil }

// Delete implements the streams.Client interface, and does nothing
func (client noLoadClient) Delete(string) error { return nil }

// TestRequire covers each way a document can name its first author, and confirms that nothing is loaded
func TestRequire(t *testing.T) {

	test := func(name string, fetchedURL string, value any, allowed bool) {
		t.Run(name, func(t *testing.T) {

			document := streams.NewDocument(value, streams.WithClient(noLoadClient{t: t}))
			err := Require(fetchedURL, document)

			if allowed {
				require.NoError(t, err)
				return
			}

			require.True(t, derp.IsForbidden(err), "a refusal is Forbidden, so that the cache deletes nothing")
		})
	}

	const fetched = "https://a.example/notes/1"
	const alice = "https://a.example/alice"
	const bob = "https://b.example/bob"

	note := func(id string, author any) map[string]any {
		return map[string]any{"id": id, "type": "Note", "attributedTo": author}
	}

	// Documents that name no author
	test("no author at all", fetched, map[string]any{"id": fetched}, true)
	test("an empty author", fetched, note(fetched, ""), true)
	test("a nil author", fetched, note(fetched, nil), true)
	test("an expanded author with no id", fetched, note(fetched, map[string]any{"name": "Bob"}), true)
	test("an empty list of authors", fetched, note(fetched, []any{}), true)
	test("an author that is not a string or an object", fetched, note(fetched, 7), true)
	test("a nil document", fetched, nil, true)
	test("a bare URL on another host", fetched, "https://b.example/notes/1", true)

	// One author
	test("an author on the same host", fetched, note(fetched, alice), true)
	test("an expanded author on the same host", fetched, note(fetched, map[string]any{"id": alice}), true)
	test("an author named with @id", fetched, note(fetched, map[string]any{"@id": alice}), true)
	test("a host in another case", fetched, note(fetched, "https://A.EXAMPLE/alice"), true)
	test("the same host on another scheme and port", fetched, note(fetched, "http://a.example:8080/alice"), true)
	test("an author on another host", fetched, note(fetched, bob), false)
	test("an expanded author on another host", fetched, note(fetched, map[string]any{"id": bob, "name": "Bob"}), false)
	test("an author named with @id on another host", fetched, note(fetched, map[string]any{"@id": bob}), false)
	test("a host that only begins with the document's", fetched, note(fetched, "https://a.example.b.example/alice"), false)
	test("a subdomain of the document's host", fetched, note(fetched, "https://social.a.example/alice"), false)
	test("an author that is not a URL", fetched, note(fetched, "alice"), false)

	// Several authors: only the first is checked
	test("two authors on the same host", fetched, note(fetched, []any{alice, "https://a.example/group"}), true)
	test("a second author on another host", fetched, note(fetched, []any{alice, bob}), true)
	test("an expanded second author on another host", fetched, note(fetched, []any{alice, map[string]any{"id": bob}}), true)
	test("a first author on another host", fetched, note(fetched, []any{bob, alice}), false)
	test("an expanded first author on another host", fetched, note(fetched, []any{map[string]any{"id": bob}, alice}), false)
	test("a first author with no id", fetched, note(fetched, []any{map[string]any{"name": "Bob"}, bob}), true)
	test("an empty first author", fetched, note(fetched, []any{"", bob}), true)
	test("a first author that is itself a list", fetched, note(fetched, []any{[]any{bob}, alice}), false)

	// Which host the document is on
	test("a document with no id uses the fetched URL", fetched, map[string]any{"attributedTo": alice}, true)
	test("a document with no id, and an author on another host", fetched, map[string]any{"attributedTo": bob}, false)
	test("the document's id wins over the fetched URL", "https://b.example/redirect", note(fetched, alice), true)
	test("the fetched URL does not vouch when the id differs", "https://b.example/redirect", note(fetched, bob), false)
	test("a document fetched by its handle", "@alice@a.example", map[string]any{"attributedTo": alice}, true)
	test("an id with no host vouches for nobody", "urn:uuid:1", note("urn:uuid:1", alice), false)
	test("no id and no fetched URL vouches for nobody", "", map[string]any{"attributedTo": alice}, false)

	// Embedded objects
	const create = "https://a.example/act/1"

	wrap := func(object any) map[string]any {
		return map[string]any{"id": create, "type": "Create", "object": object}
	}

	test("an object that is a bare URL", create, wrap("https://b.example/notes/1"), true)
	test("an embedded object by its own host's author", create, wrap(note(fetched, alice)), true)
	test("an embedded object by another host's author", create, wrap(note(fetched, bob)), false)
	test("an embedded object with no id uses its wrapper's", create, wrap(map[string]any{"attributedTo": alice}), true)
	test("an embedded object with no id, by another host's author", create, wrap(map[string]any{"attributedTo": bob}), false)
	test("another host's object by that host's own author", create, wrap(note("https://b.example/notes/1", bob)), true)
	test("another host's object credited to this host's author", create, wrap(note("https://b.example/notes/1", alice)), false)
	test("an object two levels down", create, wrap(wrap(note(fetched, bob))), false)
	test("a list of objects, the second by another host's author", create, wrap([]any{note(fetched, alice), note(fetched, bob)}), false)
	test("a list of objects that are all vouched for", create, wrap([]any{note(fetched, alice), "https://b.example/notes/1"}), true)
	test("a wrapper whose own author is on another host", create, map[string]any{"id": create, "attributedTo": bob, "object": note(fetched, alice)}, false)
}

// TestRequire_DeepNesting confirms that a deeply nested document is checked to the bottom
func TestRequire_DeepNesting(t *testing.T) {

	var value any = map[string]any{"id": "https://a.example/notes/1", "attributedTo": "https://b.example/bob"}

	for range 5000 {
		value = map[string]any{"object": value}
	}

	err := Require("https://a.example/act/1", streams.NewDocument(value))

	require.True(t, derp.IsForbidden(err))
}

// FuzzRequire confirms that no document makes Require panic, load, or return any other error
func FuzzRequire(f *testing.F) {

	f.Add("https://a.example/notes/1", `{"id":"https://a.example/notes/1","attributedTo":"https://a.example/alice"}`)
	f.Add("https://a.example/notes/1", `{"id":"https://a.example/notes/1","attributedTo":"https://b.example/bob"}`)
	f.Add("https://a.example/act/1", `{"type":"Create","object":{"attributedTo":[{"@id":"https://b.example/bob"},7,null]}}`)
	f.Add("@alice@a.example", `[{"object":[{"attributedTo":""}]},"https://b.example/1"]`)
	f.Add("", `"https://b.example/notes/1"`)
	f.Add("urn:uuid:1", `{"object":{"object":{"object":null}}}`)
	f.Add("\xff", strings.Repeat(`{"object":`, 50)+`7`+strings.Repeat(`}`, 50))

	f.Fuzz(func(t *testing.T, fetchedURL string, body string) {

		var value any

		if err := json.Unmarshal([]byte(body), &value); err != nil {
			t.Skip()
		}

		document := streams.NewDocument(value, streams.WithClient(noLoadClient{t: t}))

		if err := Require(fetchedURL, document); err != nil {
			require.True(t, derp.IsForbidden(err), "the only error is Forbidden")
		}
	})
}
