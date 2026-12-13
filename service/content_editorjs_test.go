package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestContent_editorJSToHTML_Empty confirms that a document never written, or one with no blocks, renders nothing and reports nothing
func TestContent_editorJSToHTML_Empty(t *testing.T) {

	service := editorJSContent()

	for _, raw := range []string{"", "   \n\t", "{}", `{"blocks":[]}`, `{"time":0,"blocks":[],"version":"2.31.5"}`, `{"blocks":null}`} {
		html, err := service.editorJSToHTML(raw)
		require.NoError(t, err, "rendering %q", raw)
		require.Equal(t, "", html, "rendering %q", raw)
	}
}

// TestContent_editorJSToHTML_NoEngine confirms that a Content service with no engine returns an error instead of panicking
func TestContent_editorJSToHTML_NoEngine(t *testing.T) {

	service := Content{}

	html, err := service.editorJSToHTML(`{"blocks":[{"type":"paragraph","data":{"text":"one"}}]}`)
	require.Error(t, err)
	require.Equal(t, "", html)

	// An empty document needs no engine
	html, err = service.editorJSToHTML("")
	require.NoError(t, err)
	require.Equal(t, "", html)
}

// TestContent_editorJSToHTML_Malformed confirms that a document that is not EditorJS JSON renders nothing and returns an error
func TestContent_editorJSToHTML_Malformed(t *testing.T) {

	service := editorJSContent()

	for _, raw := range []string{"not json", "{", `{"blocks":"paragraph"}`, `[]`, `"text"`, "\xff\xfe"} {
		html, err := service.editorJSToHTML(raw)
		require.Error(t, err, "rendering %q", raw)
		require.Equal(t, "", html, "rendering %q", raw)
	}
}

// TestContent_editorJSToHTML_RendersEveryBlock confirms that a document of known blocks renders in order, with no error
func TestContent_editorJSToHTML_RendersEveryBlock(t *testing.T) {

	service := editorJSContent()

	html, err := service.editorJSToHTML(`{"blocks":[
		{"type":"paragraph","data":{"text":"one"}},
		{"type":"quote","data":{"text":"two","caption":""}},
		{"type":"paragraph","data":{"text":"three"}}
	]}`)

	require.NoError(t, err)
	require.Equal(t, `<p style="text-align:">one</p><blockquote>two</blockquote><p style="text-align:">three</p>`, html)
}

// TestContent_editorJSToHTML_SkipsUnknownBlocks confirms that a block with no handler is left out,
// the blocks around it still render, and the error names every type it skipped
func TestContent_editorJSToHTML_SkipsUnknownBlocks(t *testing.T) {

	service := editorJSContent()

	html, err := service.editorJSToHTML(`{"blocks":[
		{"type":"paragraph","data":{"text":"before"}},
		{"type":"embed","data":{"service":"youtube","source":"https://example.com/v","embed":"https://example.com/e"}},
		{"type":"linkTool","data":{"link":"https://example.com/"}},
		{"type":"","data":{}},
		{"type":"paragraph","data":{"text":"after"}}
	]}`)

	require.Equal(t, `<p style="text-align:">before</p><p style="text-align:">after</p>`, html)
	require.Error(t, err)
	require.Equal(t, []any{[]string{"embed", "linkTool", ""}}, derp.Details(err))
}

// TestContent_editorJSToHTML_SkipsFailedBlocks confirms that a block whose handler refuses its data is left out,
// and that the first handler's error is kept as the cause
func TestContent_editorJSToHTML_SkipsFailedBlocks(t *testing.T) {

	service := editorJSContent()

	html, err := service.editorJSToHTML(`{"blocks":[
		{"type":"quote","data":"not an object"},
		{"type":"paragraph","data":{"text":"kept"}},
		{"type":"list","data":42},
		{"type":"attaches","data":{}}
	]}`)

	require.Equal(t, `<p style="text-align:">kept</p>`, html)
	require.Error(t, err)
	require.Equal(t, []any{[]string{"quote", "list", "attaches"}}, derp.Details(err))
	require.NotNil(t, derp.Unwrap(err), "the first handler's error is the cause")
}

// TestContent_Format_EditorJSKeepsBlocksAroundAnUnknownOne confirms that a published article keeps
// every block it can render when one block has no handler
func TestContent_Format_EditorJSKeepsBlocksAroundAnUnknownOne(t *testing.T) {

	service := editorJSContent()
	content := service.New(model.ContentFormatEditorJS, `{"blocks":[
		{"type":"paragraph","data":{"text":"one"}},
		{"type":"attaches","data":{"file":{"url":"http://localhost:8008/file"}}},
		{"type":"paragraph","data":{"text":"two"}}
	]}`)

	require.Equal(t, "<p>one</p><p>two</p>", content.HTML)
}

// TestContent_Format_EditorJSEmptyBody confirms that an article saved with no text publishes no body
func TestContent_Format_EditorJSEmptyBody(t *testing.T) {

	service := editorJSContent()

	require.Equal(t, "", service.New(model.ContentFormatEditorJS, "").HTML)
	require.Equal(t, "", service.New(model.ContentFormatEditorJS, `{"time":1,"blocks":[],"version":"2.31.5"}`).HTML)
}

// FuzzContent_editorJSToHTML confirms that no document panics the renderer, and that a
// document that does not parse returns no HTML
func FuzzContent_editorJSToHTML(f *testing.F) {

	f.Add("")
	f.Add("{}")
	f.Add(`{"blocks":[]}`)
	f.Add(`{"blocks":[{"type":"paragraph","data":{"text":"one"}}]}`)
	f.Add(`{"blocks":[{"type":"embed","data":{}},{"type":"list","data":42}]}`)
	f.Add(`{"blocks":[{"type":"table","data":{"content":[["a"]]}},{"type":"code","data":null}]}`)
	f.Add(`{"blocks":[{}]}`)
	f.Add("not json")

	service := editorJSContent()

	f.Fuzz(func(t *testing.T, raw string) {
		html, err := service.editorJSToHTML(raw)

		if err == nil {
			return
		}

		// A skipped block keeps the rest; anything else renders nothing
		if len(derp.Details(err)) == 0 {
			require.Equal(t, "", html)
		}
	})
}
