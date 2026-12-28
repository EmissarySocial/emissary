package asstrict

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/EmissarySocial/hannibal/property"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestNewTag pins how arbitrary remote values convert into a Tag
func TestNewTag(t *testing.T) {

	// check defines one conversion case
	check := func(name string, input any, want Tag) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, NewTag(input))
		})
	}

	full := Tag{Type: "Emoji", Href: "https://example.com/e", Name: ":wave:", Icon: "https://example.com/wave.png"}

	check("a map[string]any copies all four properties", map[string]any{
		"type": "Emoji", "href": "https://example.com/e", "name": ":wave:", "icon": "https://example.com/wave.png",
	}, full)

	check("a mapof.Any copies all four properties", mapof.Any{
		"type": "Emoji", "href": "https://example.com/e", "name": ":wave:", "icon": "https://example.com/wave.png",
	}, full)

	check("unknown properties are dropped", map[string]any{"type": "Hashtag", "id": "https://example.com/1", "updated": 7}, Tag{Type: "Hashtag"})
	check("nil yields the zero Tag", nil, Tag{})
	check("an empty map yields the zero Tag", map[string]any{}, Tag{})
	check("a bare string yields the zero Tag", "#hashtag", Tag{})
	check("an integer yields the zero Tag", 42, Tag{})
	check("a slice of maps yields the zero Tag", []any{map[string]any{"type": "Hashtag"}}, Tag{})
	check("a Tag value is not read back as a map", full, Tag{})
	check("a number in a string property is stringified", map[string]any{"name": 42}, Tag{Name: "42"})
	check("a boolean in a string property is stringified", map[string]any{"type": true}, Tag{Type: "true"})
	check("a nil property is the empty string", map[string]any{"href": nil}, Tag{})
	check("a nested map in a string property is the empty string", map[string]any{"icon": map[string]any{"url": "https://example.com/i.png"}}, Tag{})
	check("a slice in a string property yields its first item", map[string]any{"name": []any{"first", "second"}}, Tag{Name: "first"})
	check("unicode and whitespace pass through untouched", map[string]any{"name": "  #日本語\t"}, Tag{Name: "  #日本語\t"})
	check("invalid UTF-8 passes through untouched", map[string]any{"name": "\xff\xfe"}, Tag{Name: "\xff\xfe"})
	check("property names are case sensitive", map[string]any{"Type": "Hashtag", "NAME": "#x"}, Tag{})

	t.Run("a huge value is kept whole", func(t *testing.T) {
		huge := strings.Repeat("a", 1<<20)
		require.Equal(t, Tag{Name: huge}, NewTag(map[string]any{"name": huge}))
	})
}

// TestTag_Get pins the property lookups, including the empty icon
func TestTag_Get(t *testing.T) {

	tag := Tag{Type: "Hashtag", Href: "https://example.com/tags/go", Name: "#go", Icon: "https://example.com/go.png"}

	// check defines one lookup case
	check := func(name string, tag Tag, property_ string, want property.Value) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, tag.Get(property_))
		})
	}

	check("type", tag, "type", property.String("Hashtag"))
	check("href", tag, "href", property.String("https://example.com/tags/go"))
	check("name", tag, "name", property.String("#go"))
	check("icon", tag, "icon", property.String("https://example.com/go.png"))
	check("an empty icon is Nil", Tag{Type: "Hashtag"}, "icon", property.Nil{})
	check("an empty type is an empty String, not Nil", Tag{}, "type", property.String(""))
	check("an empty href is an empty String, not Nil", Tag{}, "href", property.String(""))
	check("an empty name is an empty String, not Nil", Tag{}, "name", property.String(""))
	check("an unknown property is Nil", tag, "id", property.Nil{})
	check("the empty property name is Nil", tag, "", property.Nil{})
	check("property names are case sensitive", tag, "Type", property.Nil{})
}

// TestTag_Set pins that Set returns a changed copy and leaves the receiver alone
func TestTag_Set(t *testing.T) {

	original := Tag{Type: "Hashtag", Href: "https://example.com/tags/go", Name: "#go"}

	// check defines one assignment case
	check := func(name string, property_ string, value any, want Tag) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, original.Set(property_, value))
			require.Equal(t, Tag{Type: "Hashtag", Href: "https://example.com/tags/go", Name: "#go"}, original, "the receiver must not change")
		})
	}

	check("type", "type", "Mention", Tag{Type: "Mention", Href: "https://example.com/tags/go", Name: "#go"})
	check("href", "href", "https://other.example/", Tag{Type: "Hashtag", Href: "https://other.example/", Name: "#go"})
	check("name", "name", "#rust", Tag{Type: "Hashtag", Href: "https://example.com/tags/go", Name: "#rust"})
	check("icon", "icon", "https://example.com/i.png", Tag{Type: "Hashtag", Href: "https://example.com/tags/go", Name: "#go", Icon: "https://example.com/i.png"})
	check("an unknown property changes nothing", "id", "https://example.com/1", original)
	check("the empty property name changes nothing", "", "x", original)
	check("nil clears the property", "name", nil, Tag{Type: "Hashtag", Href: "https://example.com/tags/go"})
	check("a number is stringified", "name", 12, Tag{Type: "Hashtag", Href: "https://example.com/tags/go", Name: "12"})
	check("a map becomes the empty string", "href", map[string]any{"href": "x"}, Tag{Type: "Hashtag", Name: "#go"})
	check("a slice yields its first item", "type", []string{"Emoji", "Hashtag"}, Tag{Type: "Emoji", Href: "https://example.com/tags/go", Name: "#go"})
}

// TestTag_ValueMethods pins the single-value behavior of the property.Value methods
func TestTag_ValueMethods(t *testing.T) {

	tag := Tag{Type: "Mention", Href: "https://example.com/@alice", Name: "@alice"}

	require.Equal(t, tag, tag.Head())
	require.Equal(t, property.Nil{}, tag.Tail())
	require.Equal(t, 1, tag.Len())
	require.False(t, tag.IsNil())
	require.Equal(t, tag, tag.Raw())
	cloned, err := tag.Clone()
	require.NoError(t, err)
	require.Equal(t, tag, cloned)

	// The zero Tag still counts as one non-nil value
	require.Equal(t, 1, Tag{}.Len())
	require.False(t, Tag{}.IsNil())
	require.Equal(t, Tag{}, Tag{}.Head())
}

// TestTag_Map pins the map form, which omits an empty icon but keeps the other empty properties
func TestTag_Map(t *testing.T) {

	t.Run("a tag without an icon has no icon key", func(t *testing.T) {
		tag := Tag{Type: "Mention", Href: "https://example.com/@alice", Name: "@alice"}
		require.Equal(t, map[string]any{"type": "Mention", "href": "https://example.com/@alice", "name": "@alice"}, tag.Map())
	})

	t.Run("a tag with an icon includes it", func(t *testing.T) {
		tag := Tag{Type: "Emoji", Name: ":wave:", Icon: "https://example.com/wave.png"}
		require.Equal(t, map[string]any{"type": "Emoji", "href": "", "name": ":wave:", "icon": "https://example.com/wave.png"}, tag.Map())
	})

	t.Run("the zero Tag keeps three empty keys", func(t *testing.T) {
		require.Equal(t, map[string]any{"type": "", "href": "", "name": ""}, Tag{}.Map())
	})

	t.Run("NewTag reverses Map", func(t *testing.T) {
		tag := Tag{Type: "Emoji", Href: "https://example.com/e", Name: ":wave:", Icon: "https://example.com/wave.png"}
		require.Equal(t, tag, NewTag(tag.Map()))
	})
}

// TestTag_JSON pins the JSON field names and the omitted empty icon
func TestTag_JSON(t *testing.T) {

	encoded, err := json.Marshal(Tag{Type: "Hashtag", Href: "https://example.com/tags/go", Name: "#go"})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"Hashtag","href":"https://example.com/tags/go","name":"#go"}`, string(encoded))

	encoded, err = json.Marshal(Tag{Icon: "https://example.com/i.png"})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"","href":"","name":"","icon":"https://example.com/i.png"}`, string(encoded))
}

// TestNewSlice_OfTags pins how the remote "tag" property shapes convert through NewTag
func TestNewSlice_OfTags(t *testing.T) {

	// check defines one conversion case
	check := func(name string, input any, want Slice[Tag]) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, NewSlice(NewTag, input))
		})
	}

	check("nil is an empty slice", nil, Slice[Tag]{})
	check("an empty array is an empty slice", []any{}, Slice[Tag]{})

	// Looks wrong: ActivityStreams allows a lone tag object, and this drops it (slice.go:14)
	check("a single object is dropped", map[string]any{"type": "Hashtag", "name": "#go"}, Slice[Tag]{})
	check("a bare string becomes one zero Tag", "#go", Slice[Tag]{{}})

	check("an array of objects keeps its order", []any{
		map[string]any{"type": "Hashtag", "name": "#go"},
		map[string]any{"type": "Mention", "href": "https://example.com/@alice"},
	}, Slice[Tag]{{Type: "Hashtag", Name: "#go"}, {Type: "Mention", Href: "https://example.com/@alice"}})

	check("mixed junk items become zero Tags in place", []any{
		"#go", nil, 7, []any{map[string]any{"type": "Hashtag"}}, map[string]any{"type": "Emoji"},
	}, Slice[Tag]{{}, {}, {}, {}, {Type: "Emoji"}})
}

// FuzzNewTag feeds arbitrary JSON to NewTag and checks that Map and NewTag round-trip
func FuzzNewTag(f *testing.F) {

	f.Add(`{"type":"Hashtag","href":"https://example.com/tags/go","name":"#go"}`)
	f.Add(`{"type":"Emoji","name":":wave:","icon":"https://example.com/wave.png"}`)
	f.Add(`{"type":["Emoji","Hashtag"],"name":{"en":"x"},"href":null,"icon":12.5}`)
	f.Add(`"#go"`)
	f.Add(`[{"type":"Hashtag"},[[["nested"]]]]`)
	f.Add(`null`)
	f.Add(`{"name":"\ud800"}`)
	f.Add(`123456789012345678901234567890`)
	f.Add(`{`)

	f.Fuzz(func(t *testing.T, input string) {

		var value any
		if err := json.Unmarshal([]byte(input), &value); err != nil {
			value = input
		}

		tag := NewTag(value)

		// Map and NewTag are inverses for any Tag
		require.Equal(t, tag, NewTag(tag.Map()))

		// An empty icon reads as Nil; every other property reads as a String
		require.Equal(t, tag.Icon == "", tag.Get("icon").IsNil())
		require.Equal(t, property.String(tag.Name), tag.Get("name"))

		// Decoded JSON is always valid UTF-8, so the Tag must be too
		if utf8.ValidString(input) {
			require.True(t, utf8.ValidString(tag.Type+tag.Href+tag.Name+tag.Icon))
		}

		// The slice form never panics, and never loses an item
		slice := NewSlice(NewTag, value)
		require.Equal(t, len(slice), len(slice.SliceOfMap()))
	})
}
