package asnormalizer

import (
	"strings"
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/stretchr/testify/require"
)

// toolsEmptyAttachment is what Attachment returns for an item with no readable properties
func toolsEmptyAttachment() map[string]any {
	return map[string]any{"type": "Unknown", "name": "", "mediaType": "", "url": "", "height": 0, "width": 0, "content": ""}
}

// TestAttachment pins the seven properties kept for each attachment, in every shape servers send
func TestAttachment(t *testing.T) {

	// check defines one normalization case
	check := func(name string, input any, want []map[string]any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, Attachment(streams.NewDocument(input)))
		})
	}

	check("nil yields an empty list", nil, []map[string]any{})
	check("an empty array yields an empty list", []any{}, []map[string]any{})
	check("a lone empty object yields an empty list", map[string]any{}, []map[string]any{})

	check("a full image keeps url over href and content over value", []any{map[string]any{
		"type": "Image", "name": "n", "mediaType": "image/png", "url": "https://e.example/a.png", "href": "https://e.example/h.png",
		"height": 3, "width": 4, "content": "c", "value": "v", "blurhash": "dropped",
	}}, []map[string]any{{"type": "Image", "name": "n", "mediaType": "image/png", "url": "https://e.example/a.png", "height": 3, "width": 4, "content": "c"}})

	check("a profile field's value becomes the content, sanitized", []any{map[string]any{
		"type": "PropertyValue", "name": "site", "value": `<a href="https://x.example" onclick="x()">x</a><script>alert(1)</script>`,
	}}, []map[string]any{{"type": "PropertyValue", "name": "site", "mediaType": "", "url": "", "height": 0, "width": 0, "content": "x"}})

	check("a link falls back to its href", []any{map[string]any{"type": "Link", "href": "https://e.example/h.png"}},
		[]map[string]any{{"type": "Link", "name": "", "mediaType": "", "url": "https://e.example/h.png", "height": 0, "width": 0, "content": ""}})

	check("string and negative dimensions are read as integers", []any{map[string]any{"width": "12", "height": -1}},
		[]map[string]any{{"type": "Unknown", "name": "", "mediaType": "", "url": "", "height": -1, "width": 12, "content": ""}})

	check("a single object is one attachment", map[string]any{"type": "Audio", "url": "https://e.example/a.mp3", "mediaType": "audio/mpeg"},
		[]map[string]any{{"type": "Audio", "name": "", "mediaType": "audio/mpeg", "url": "https://e.example/a.mp3", "height": 0, "width": 0, "content": ""}})

	check("a list of urls keeps the first link's href", map[string]any{"type": "Image", "url": []any{map[string]any{"href": "https://e.example/u1"}, "https://e.example/u2"}},
		[]map[string]any{{"type": "Image", "name": "", "mediaType": "", "url": "https://e.example/u1", "height": 0, "width": 0, "content": ""}})

	// withURL is an attachment about which only the address is known
	withURL := func(url string) map[string]any {
		result := toolsEmptyAttachment()
		result["url"] = url
		return result
	}

	check("a bare URL keeps its address", "https://e.example/bare.png", []map[string]any{withURL("https://e.example/bare.png")})

	// Looks wrong: a number or a nested word is no address, and is stored as one
	check("each junk item keeps its place, with its text as the address", []any{"https://e.example/bare.png", 7, nil, []any{"nested"}, map[string]any{}},
		[]map[string]any{withURL("https://e.example/bare.png"), withURL("7"), toolsEmptyAttachment(), withURL("nested"), toolsEmptyAttachment()})

	check("order and duplicates are kept", []any{
		map[string]any{"type": "Image", "url": "https://e.example/1"},
		map[string]any{"type": "Image", "url": "https://e.example/2"},
		map[string]any{"type": "Image", "url": "https://e.example/1"},
	}, []map[string]any{
		{"type": "Image", "name": "", "mediaType": "", "url": "https://e.example/1", "height": 0, "width": 0, "content": ""},
		{"type": "Image", "name": "", "mediaType": "", "url": "https://e.example/2", "height": 0, "width": 0, "content": ""},
		{"type": "Image", "name": "", "mediaType": "", "url": "https://e.example/1", "height": 0, "width": 0, "content": ""},
	})

	t.Run("the zero Document yields an empty list", func(t *testing.T) {
		require.Equal(t, []map[string]any{}, Attachment(streams.Document{}))
	})

	t.Run("a huge list keeps every item", func(t *testing.T) {
		items := make([]any, 5000)
		for index := range items {
			items[index] = map[string]any{"type": "Image", "name": strings.Repeat("n", 100)}
		}

		result := Attachment(streams.NewDocument(items))

		require.Len(t, result, 5000)
		require.Equal(t, strings.Repeat("n", 100), result[4999]["name"])
	})
}

// FuzzAttachment feeds arbitrary JSON to Attachment and checks the fixed shape of every item
func FuzzAttachment(f *testing.F) {

	f.Add(`[{"type":"Image","name":"n","mediaType":"image/png","url":"https://e.example/a.png","height":3,"width":4,"content":"c"}]`)
	f.Add(`{"type":"PropertyValue","name":"site","value":"<a href=\"https://x.example\">x</a>"}`)
	f.Add(`["https://e.example/bare.png",7,null,["nested"],{}]`)
	f.Add(`{"url":[{"href":"https://e.example/u1"},"https://e.example/u2"],"width":"12","height":-1}`)
	f.Add(`{"width":1e400,"height":99999999999999999999,"content":{"en":"x"},"value":[1,2]}`)
	f.Add(`null`)
	f.Add(`{}`)
	f.Add(`"x"`)

	f.Fuzz(func(t *testing.T, input string) {

		document := toolsParseJSON(t, input)
		result := Attachment(document)

		// At most one result per item, each with the same seven keys
		require.LessOrEqual(t, len(result), document.Len())

		for _, item := range result {
			require.Len(t, item, 7)
			require.IsType(t, "", item["type"])
			require.IsType(t, "", item["url"])
			require.IsType(t, "", item["content"])
			require.IsType(t, 0, item["width"])
			require.IsType(t, 0, item["height"])
		}
	})
}
