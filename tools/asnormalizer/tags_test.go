package asnormalizer

import (
	"strings"
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestTags_SelfReferencingRelLoadsNothing confirms that a rel naming a document whose "next" is
// itself is read as a value, and never fetched.
func TestTags_SelfReferencingRelLoadsNothing(t *testing.T) {

	const actorURL = "https://example.com/alice"
	const loopURL = "https://example.com/loop"

	actor := testActor(actorURL)
	actor[vocab.PropertyTag] = []any{
		map[string]any{
			vocab.PropertyType: emojiTagType,
			vocab.PropertyName: ":blob:",
			vocab.PropertyRel:  loopURL,
		},
	}

	inner, root, _ := newTestStack(map[string]map[string]any{
		actorURL: actor,
		loopURL:  {vocab.PropertyID: loopURL, vocab.PropertyNext: loopURL},
	})

	result, err := root.Load(actorURL)
	require.NoError(t, err)

	require.Zero(t, inner.loads(loopURL), "the rel was fetched")
	require.Equal(t, 1, result.Tag().Len())
	require.Equal(t, ":blob:", result.Tag().Head().Name())
}

// TestTags_RefusesAnInternalRelInAnyPosition confirms that a "--emissary-" rel refuses its tag
// wherever it sits in the rel list, and that every other rel keeps it.
func TestTags_RefusesAnInternalRelInAnyPosition(t *testing.T) {

	// test normalizes one Hashtag with the given rel, and checks whether it was kept
	test := func(rel any, kept bool) {
		t.Helper()

		tag := map[string]any{
			vocab.PropertyType: vocab.LinkTypeHashtag,
			vocab.PropertyName: "#uspol",
		}

		if rel != nil {
			tag[vocab.PropertyRel] = rel
		}

		result := Tags(streams.NewDocument([]any{tag}))

		if kept {
			require.Len(t, result, 1, "rel %#v", rel)
			require.Equal(t, "#uspol", result[0][vocab.PropertyName], "rel %#v", rel)
			return
		}

		require.Empty(t, result, "rel %#v", rel)
	}

	// Tags with no internal rel are kept
	test(nil, true)
	test("alternate", true)
	test([]any{}, true)
	test([]any{"alternate", "me"}, true)
	test("emissary-internal", true)
	test("x--emissary-internal", true)

	// Tags with an internal rel are refused, in any position
	test("--emissary-internal", false)
	test([]any{"--emissary-internal"}, false)
	test([]any{"--emissary-internal", "alternate"}, false)
	test([]any{"alternate", "--emissary-internal"}, false)
	test([]any{"alternate", "", "--emissary-internal"}, false)
}

// TestIsWebURL pins which strings count as a web address
func TestIsWebURL(t *testing.T) {

	// check defines one case
	check := func(name string, value string, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, isWebURL(value))
		})
	}

	check("https with a host", "https://cdn.example.com/a.png", true)
	check("http with a host", "http://cdn.example.com/a.png", true)
	check("a host with a port and query", "https://cdn.example.com:8443/a.png?x=1#frag", true)
	check("an IP address host", "http://127.0.0.1/a.png", true)
	check("a host with credentials", "https://user:pass@cdn.example.com/a.png", true)
	check("an internationalized host", "https://例え.jp/a.png", true)
	check("a host alone", "https://cdn.example.com", true)

	check("the empty string", "", false)
	check("whitespace", "   ", false)
	check("a relative path", "/images/a.png", false)
	check("a protocol-relative address", "//cdn.example.com/a.png", false)
	check("https with no host", "https:///a.png", false)
	check("https with no slashes", "https:cdn.example.com", false)
	check("javascript", "javascript:alert(1)", false)
	check("a data URL", "data:image/png;base64,AAAA", false)
	check("ftp", "ftp://cdn.example.com/a.png", false)
	check("a control character fails to parse", "https://cdn.example.com/\x7f", false)
	check("a bad percent escape in the host fails to parse", "https://%zz/a.png", false)
	check("a leading space fails to parse", " https://cdn.example.com/a.png", false)
	check("invalid UTF-8 in the path still counts", "https://cdn.example.com/\xff", true)

	// url.Parse lowercases the scheme, so mixed case counts
	check("an uppercase scheme", "HTTPS://cdn.example.com/a.png", true)
	check("a mixed case scheme", "hTTp://cdn.example.com/a.png", true)
}

// TestTags_Shapes pins the result for every shape the "tag" property arrives in
func TestTags_Shapes(t *testing.T) {

	// check defines one normalization case
	check := func(name string, input any, want []map[string]any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, Tags(streams.NewDocument(input)))
		})
	}

	empty := map[string]any{"type": "Unknown", "href": "", "name": ""}

	check("nil yields an empty list", nil, []map[string]any{})
	check("an empty array yields an empty list", []any{}, []map[string]any{})
	check("a lone empty object yields an empty list", map[string]any{}, []map[string]any{})
	check("a single object is one tag", map[string]any{"type": "Hashtag", "name": "#one"}, []map[string]any{{"type": "Hashtag", "href": "", "name": "#one"}})
	check("a bare string becomes an href", "#one", []map[string]any{{"type": "Unknown", "href": "#one", "name": ""}})
	check("a number becomes an empty tag", 7, []map[string]any{empty})
	check("null and empty items become empty tags", []any{nil, map[string]any{}}, []map[string]any{empty, empty})
	check("a nested array reads as its first item", []any{[]any{map[string]any{"type": "Hashtag", "name": "#nested"}, map[string]any{"type": "Hashtag", "name": "#lost"}}}, []map[string]any{{"type": "Hashtag", "href": "", "name": "#nested"}})
	check("href wins over id", map[string]any{"type": "Mention", "href": "https://e.example/h", "id": "https://e.example/i", "name": "@a"}, []map[string]any{{"type": "Mention", "href": "https://e.example/h", "name": "@a"}})
	check("id stands in for a missing href", map[string]any{"type": "Mention", "id": "https://e.example/i"}, []map[string]any{{"type": "Mention", "href": "https://e.example/i", "name": ""}})
	check("unknown properties are dropped", map[string]any{"type": "Hashtag", "name": "#x", "updated": "2026-01-01T00:00:00Z"}, []map[string]any{{"type": "Hashtag", "href": "", "name": "#x"}})
	check("a name is not trimmed or folded", map[string]any{"type": "Hashtag", "name": "  #MiXed 日本語 "}, []map[string]any{{"type": "Hashtag", "href": "", "name": "  #MiXed 日本語 "}})
	check("duplicates are kept in order", []any{map[string]any{"name": "#a"}, map[string]any{"name": "#b"}, map[string]any{"name": "#a"}},
		[]map[string]any{{"type": "Unknown", "href": "", "name": "#a"}, {"type": "Unknown", "href": "", "name": "#b"}, {"type": "Unknown", "href": "", "name": "#a"}})

	check("an emoji keeps a bare-string icon", map[string]any{"type": "Emoji", "name": ":a:", "icon": "https://e.example/i.png"}, []map[string]any{{"type": "Emoji", "href": "", "name": ":a:", "icon": "https://e.example/i.png"}})
	check("an emoji keeps an http icon", map[string]any{"type": "Emoji", "icon": map[string]any{"url": "http://e.example/i.png"}}, []map[string]any{{"type": "Emoji", "href": "", "name": "", "icon": "http://e.example/i.png"}})
	check("an emoji drops an icon with no host", map[string]any{"type": "Emoji", "icon": map[string]any{"url": "https:///nohost"}}, []map[string]any{{"type": "Emoji", "href": "", "name": ""}})
	check("an emoji drops an icon that fails to parse", map[string]any{"type": "Emoji", "icon": map[string]any{"url": "https://e.example/\x7f"}}, []map[string]any{{"type": "Emoji", "href": "", "name": ""}})
	check("an emoji with no icon has no icon key", map[string]any{"type": "Emoji", "name": ":a:"}, []map[string]any{{"type": "Emoji", "href": "", "name": ":a:"}})
	check("the emoji type is case sensitive", map[string]any{"type": "emoji", "icon": map[string]any{"url": "https://e.example/i.png"}}, []map[string]any{{"type": "emoji", "href": "", "name": ""}})

	check("an internal rel removes only its own tag", []any{
		map[string]any{"type": "Hashtag", "name": "#kept"},
		map[string]any{"type": "Hashtag", "name": "#refused", "rel": "--emissary-internal"},
		map[string]any{"type": "Hashtag", "name": "#also-kept", "rel": "--EMISSARY-internal"},
	}, []map[string]any{{"type": "Hashtag", "href": "", "name": "#kept"}, {"type": "Hashtag", "href": "", "name": "#also-kept"}})

	check("the bare prefix is itself refused", map[string]any{"name": "#x", "rel": "--emissary-"}, []map[string]any{})
	check("a prefix with leading whitespace is kept", map[string]any{"name": "#x", "rel": " --emissary-x"}, []map[string]any{{"type": "Unknown", "href": "", "name": "#x"}})

	t.Run("the zero Document yields an empty list", func(t *testing.T) {
		require.Equal(t, []map[string]any{}, Tags(streams.Document{}))
	})
}

// FuzzIsWebURL checks that a web address always parses to an http or https URL with a host
func FuzzIsWebURL(f *testing.F) {

	f.Add("https://cdn.example.com/a.png")
	f.Add("HTTP://cdn.example.com")
	f.Add("https:///a.png")
	f.Add("javascript:alert(1)")
	f.Add("https://%zz/a.png")
	f.Add("https://cdn.example.com/\x7f")
	f.Add("")
	f.Add("//cdn.example.com/a.png")
	f.Add("\xff\xfe")

	f.Fuzz(func(t *testing.T, value string) {

		if !isWebURL(value) {
			return
		}

		lowered := strings.ToLower(value)
		require.True(t, strings.HasPrefix(lowered, "http://") || strings.HasPrefix(lowered, "https://"), "%q", value)
	})
}

// FuzzTags feeds arbitrary JSON to Tags and checks the rules every surviving tag obeys
func FuzzTags(f *testing.F) {

	f.Add(`[{"type":"Hashtag","href":"https://example.com/tags/cats","name":"#cats"}]`)
	f.Add(`[{"type":"Emoji","id":"https://e.example/e","name":":a:","icon":{"type":"Image","url":"https://e.example/i.png"}}]`)
	f.Add(`[{"type":"Emoji","icon":{"url":"javascript:alert(1)"}},{"type":"Emoji","icon":"https:///nohost"}]`)
	f.Add(`{"type":"Hashtag","name":"#x","rel":["alternate","","--emissary-internal"]}`)
	f.Add(`["#bare",7,null,{},[{"type":"Hashtag","name":"#nested"}]]`)
	f.Add(`{"rel":{"next":"https://example.com/loop"},"icon":[[{"url":["http://a.example"]}]]}`)
	f.Add(`"#one"`)
	f.Add(`null`)

	f.Fuzz(func(t *testing.T, input string) {

		document := toolsParseJSON(t, input)
		result := Tags(document)

		// A tag is only ever dropped, never added
		require.LessOrEqual(t, len(result), document.Len())

		for _, tag := range result {

			require.IsType(t, "", tag["type"])
			require.IsType(t, "", tag["href"])
			require.IsType(t, "", tag["name"])

			icon, hasIcon := tag["icon"]

			if !hasIcon {
				require.Len(t, tag, 3)
				continue
			}

			// Only an Emoji keeps an icon, and only when it is a web address
			require.Len(t, tag, 4)
			require.Equal(t, emojiTagType, tag["type"])
			require.True(t, isWebURL(icon.(string)), "%q", icon)
		}
	})
}
