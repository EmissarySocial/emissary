package service

import (
	"regexp"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/rosetta/html"
	"github.com/davidscottmills/goeditorjs"
	"github.com/stretchr/testify/require"
	nethtml "golang.org/x/net/html"
)

// TestContent_ApplyTags confirms that a #hashtag is wrapped in a link to the given base URL.
func TestContent_ApplyTags(t *testing.T) {
	service := &Content{}

	content := model.NewContent()
	content.HTML = "Testing hashtags #travel here"

	service.ApplyTags(&content, "/search?q=", []string{"travel"})

	require.Equal(t, `Testing hashtags <a href="/search?q=%23travel" target="_blank" rel="noopener noreferrer">#travel</a> here`, content.HTML)
}

// TestContent_ApplyTags_Multiple confirms that every hashtag in the list is linked.
func TestContent_ApplyTags_Multiple(t *testing.T) {
	service := &Content{}

	content := model.NewContent()
	content.HTML = "#travel and #Food2024"

	service.ApplyTags(&content, "/search?q=", []string{"travel", "Food2024"})

	require.Equal(t, `<a href="/search?q=%23travel" target="_blank" rel="noopener noreferrer">#travel</a> and <a href="/search?q=%23Food2024" target="_blank" rel="noopener noreferrer">#Food2024</a>`, content.HTML)
}

// TestContent_ApplyTags_EmptyContent confirms that empty content is left untouched.
func TestContent_ApplyTags_EmptyContent(t *testing.T) {
	service := &Content{}

	content := model.NewContent()

	service.ApplyTags(&content, "/search?q=", []string{"travel"})

	require.Equal(t, "", content.HTML)
}

// TestContent_ApplyTags_SkipsEmptyTag confirms that an empty tag name is ignored.
func TestContent_ApplyTags_SkipsEmptyTag(t *testing.T) {
	service := &Content{}

	content := model.NewContent()
	content.HTML = "no #tag change for empty"

	service.ApplyTags(&content, "/search?q=", []string{""})

	require.Equal(t, "no #tag change for empty", content.HTML)
}

// TestContent_ApplyTags_Idempotent confirms that linkifying twice does not nest anchors.
func TestContent_ApplyTags_Idempotent(t *testing.T) {
	service := &Content{}

	content := model.NewContent()
	content.HTML = "Testing #travel here"

	service.ApplyTags(&content, "/search?q=", []string{"travel"})
	first := content.HTML

	service.ApplyTags(&content, "/search?q=", []string{"travel"})

	require.Equal(t, first, content.HTML, "second pass must not re-wrap the existing link")
}

// TestContent_ApplyTags_EscapesHostileTag confirms that a database-sourced tag name cannot break out of the
// href attribute or inject markup into the anchor text.
func TestContent_ApplyTags_EscapesHostileTag(t *testing.T) {
	service := &Content{}

	hostile := `evil"><img src=x>`

	content := model.NewContent()
	content.HTML = `before #` + hostile + ` after`

	service.ApplyTags(&content, "/search?q=", []string{hostile})

	// The raw injected markup must not survive, and the attribute must not be broken out of
	require.NotContains(t, content.HTML, "<img")
	require.NotContains(t, content.HTML, `"><`)

	// The tag must appear URL-escaped in the href and HTML-escaped in the label
	require.Contains(t, content.HTML, `%3Cimg`)
	require.Contains(t, content.HTML, `&lt;img`)
}

// contentEventHandler matches an on* event handler inside a real HTML tag.
var contentEventHandler = regexp.MustCompile(`(?is)<[^>]*[\s/]on[a-z]+\s*=`)

// contentScriptURL matches a javascript: scheme used as a URL inside a real HTML tag.
var contentScriptURL = regexp.MustCompile(`(?is)<[^>]*=\s*["']?\s*javascript:`)

// TestContent_Format_SanitizesEveryFormat confirms that Content.Format emits no executable
// markup, whichever source format it was given.  Markdown is converted by the shared
// converter (which sanitizes), and every format is sanitized again on the way out, so no
// source format is a path for injected script.
func TestContent_Format_SanitizesEveryFormat(t *testing.T) {

	service := &Content{}

	hostile := []string{
		"<script>alert(1)</script>",
		"# Title\n\n<script>alert(1)</script>",
		"<img src=x onerror=alert(1)>",
		"[link](javascript:alert(1))",
		"<a href=\"javascript:alert(1)\">click</a>",
		"<iframe src=\"javascript:alert(1)\"></iframe>",
		"<div onclick=\"alert(1)\">x</div>",
	}

	for _, format := range []string{model.ContentFormatMarkdown, model.ContentFormatHTML} {
		for _, raw := range hostile {

			content := service.New(format, raw)

			require.NotContains(t, strings.ToLower(content.HTML), "<script", "format %s, raw %q", format, raw)
			require.NotRegexp(t, contentEventHandler, content.HTML, "format %s, raw %q", format, raw)
			require.NotRegexp(t, contentScriptURL, content.HTML, "format %s, raw %q", format, raw)
		}
	}
}

// TestContent_Format_MarkdownStillRenders confirms that sanitizing does not defeat the
// conversion itself -- safe Markdown must still produce real markup.
func TestContent_Format_MarkdownStillRenders(t *testing.T) {

	service := &Content{}
	content := service.New(model.ContentFormatMarkdown, "# Title\n\n**bold**")

	require.Contains(t, content.HTML, "<h1")
	require.Contains(t, content.HTML, "<strong>bold</strong>")
}

// TestContent_Format_UnknownFormatIsEmpty confirms that an unrecognized format yields no
// HTML at all, rather than passing the raw source through unconverted.
func TestContent_Format_UnknownFormatIsEmpty(t *testing.T) {

	service := &Content{}
	content := service.New("NOT-A-FORMAT", "<script>alert(1)</script>")

	require.Equal(t, "", content.HTML)
}

// editorJSContent returns a Content service whose EditorJS engine has the paragraph handler,
// with the block renderers that NewContent registers over it
func editorJSContent() Content {
	engine := goeditorjs.NewHTMLEngine()
	engine.RegisterBlockHandlers(&goeditorjs.ParagraphHandler{})
	return NewContent(engine)
}

// TestContent_Format_EditorJSKeepsInlineMarkup confirms that an EditorJS document publishes its
// line breaks, links, and colors, in paragraphs and in list items alike
func TestContent_Format_EditorJSKeepsInlineMarkup(t *testing.T) {

	service := editorJSContent()
	content := service.New(model.ContentFormatEditorJS, `{"blocks":[
		{"type":"paragraph","data":{"text":"one<br>two <span class=\"cdx-text-color\" style=\"color: #0055cc;\">blue</span>"}},
		{"type":"list","data":{"style":"unordered","items":[{"content":"<b>bold</b> <a href=\"https://example.com/\">link</a><br>next","items":[]}]}}
	]}`)

	require.Equal(t, `<p>one<br>two <span class="cdx-text-color" style="color: #0055cc">blue</span></p><ul><li><b>bold</b> <a href="https://example.com/" rel="nofollow">link</a><br>next</li></ul>`, content.HTML)
}

// TestContent_Format_EditorJSSanitizesListItems confirms that a list item's HTML, which its
// renderer writes unescaped, is sanitized on the way out like every other block
func TestContent_Format_EditorJSSanitizesListItems(t *testing.T) {

	service := editorJSContent()
	content := service.New(model.ContentFormatEditorJS, `{"blocks":[{"type":"list","data":{"style":"ordered","items":[
		{"content":"<script>alert(1)</script><img src=\"x\" onerror=\"alert(2)\"><a href=\"javascript:alert(3)\">a</a><span style=\"position: fixed; color: red\">b</span>","items":[]}
	]}}]}`)

	require.Equal(t, `<ol><li><img src="x">a<span style="color: red">b</span></li></ol>`, content.HTML)
	require.NotContains(t, strings.ToLower(content.HTML), "<script")
	require.NotRegexp(t, contentEventHandler, content.HTML)
	require.NotRegexp(t, contentScriptURL, content.HTML)
}

// TestContent_NewHardWraps verifies that hard wraps turn a line break into a <br>, and that the record is still MARKDOWN
func TestContent_NewHardWraps(t *testing.T) {

	service := Content{}

	hard := service.NewHardWraps("one\ntwo")
	require.Equal(t, model.ContentFormatMarkdown, hard.Format)
	require.Equal(t, "one\ntwo", hard.Raw)
	require.Equal(t, "<p>one<br>\ntwo</p>\n", hard.HTML)

	soft := service.New(model.ContentFormatMarkdown, "one\ntwo")
	require.Equal(t, "<p>one\ntwo</p>\n", soft.HTML)
}

// TestContent_ApplyLinks_ImageAddressRunsNoScript confirms that a URL inside an image's address is
// never linked, so it cannot close the attribute and add an event handler (BUG-006022)
func TestContent_ApplyLinks_ImageAddressRunsNoScript(t *testing.T) {

	content := replyContent(`<img src="https://a.example/x/onerror=alert(document.domain)//">`)

	require.Equal(t, `<img src="https://a.example/x/onerror=alert(document.domain)//">`, content.HTML)
	requireNoEventHandler(t, content.HTML)
}

// TestContent_ApplyLinks_ImageKeepsItsAddress confirms that a reply holding an image keeps it, and
// that a URL at the end of a sentence is linked without its period or the closing tag
func TestContent_ApplyLinks_ImageKeepsItsAddress(t *testing.T) {

	content := replyContent(`<p>see <img src="https://cdn.example/cat.png" alt="cat"> and https://example.com/page.</p>`)

	require.Equal(t, `<p>see <img src="https://cdn.example/cat.png" alt="cat"> and <a href="https://example.com/page" rel="nofollow">https://example.com/page</a>.</p>`, content.HTML)
}

// TestContent_ApplyLinks_KeepsAmpersands confirms that an ampersand in a query string stays one entity
func TestContent_ApplyLinks_KeepsAmpersands(t *testing.T) {

	content := replyContent(`https://example.com/?a=1&amp;b=2`)

	require.Equal(t, `<a href="https://example.com/?a=1&amp;b=2" rel="nofollow">https://example.com/?a=1&amp;b=2</a>`, content.HTML)
}

// TestContent_ApplyLinks_Idempotent confirms that applying links to linked content changes nothing
func TestContent_ApplyLinks_Idempotent(t *testing.T) {

	service := Content{}
	content := replyContent(`<p>one https://example.com and two https://example.org.</p>`)
	once := content.HTML

	service.ApplyLinks(&content)
	require.Equal(t, once, content.HTML)
}

// TestContent_ApplyLinks_Sanitizes confirms that ApplyLinks sanitizes what it is given, whatever its source
func TestContent_ApplyLinks_Sanitizes(t *testing.T) {

	service := Content{}
	content := model.Content{Format: model.ContentFormatHTML, HTML: `<p onclick="alert(1)">https://example.com</p><script>alert(2)</script>`}

	service.ApplyLinks(&content)

	require.Equal(t, `<p><a href="https://example.com" rel="nofollow">https://example.com</a></p>`, content.HTML)
}

// replyContent runs a raw body through the steps the reply Template runs: edit-content as HTML,
// then process-content with remove-html and add-links
func replyContent(raw string) model.Content {

	service := Content{}

	result := service.New(model.ContentFormatHTML, raw)
	result.HTML = html.RemoveAnchors(result.HTML)
	service.ApplyLinks(&result)

	return result
}

// requireNoEventHandler fails if a browser would read any attribute in the HTML as an event handler.
// It tokenizes, because a pattern cannot tell an attribute from text inside a quoted value.
func requireNoEventHandler(t *testing.T, value string) {

	t.Helper()

	tokenizer := nethtml.NewTokenizer(strings.NewReader(value))

	for tokenizer.Next() != nethtml.ErrorToken {
		token := tokenizer.Token()
		for _, attribute := range token.Attr {
			require.False(t, strings.HasPrefix(attribute.Key, "on"), "<%s> contains the event handler %q", token.Data, attribute.Key)
		}
	}
}
