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

/******************************************
 * Pinning tests for the rest of content.go
 ******************************************/

// TestContent_Format_Text pins that plain text is escaped and wrapped in paragraphs
func TestContent_Format_Text(t *testing.T) {

	service := editorJSContent()

	// check renders one plain-text value and compares the HTML
	check := func(name string, raw string, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			content := service.New(model.ContentFormatText, raw)
			require.Equal(t, model.ContentFormatText, content.Format)
			require.Equal(t, raw, content.Raw)
			require.Equal(t, expected, content.HTML)
		})
	}

	check("empty text renders nothing", "", "")
	check("whitespace alone renders nothing", " \n\t ", "")
	check("one line is one paragraph", "hello", "<p>hello</p>")
	check("a blank line starts a new paragraph", "one\n\ntwo", "<p>one</p><p>two</p>")
	check("markup is escaped", "<b>bold</b>", "<p>&lt;b&gt;bold&lt;/b&gt;</p>")
}

// TestContent_Format_HTML pins that HTML passes through the sanitizer and nothing else
func TestContent_Format_HTML(t *testing.T) {

	service := editorJSContent()

	content := service.New(model.ContentFormatHTML, "<p>hello <em>there</em></p>")
	require.Equal(t, "<p>hello <em>there</em></p>", content.HTML)

	content = service.New(model.ContentFormatHTML, "")
	require.Equal(t, "", content.HTML)
}

// TestContent_Format_EditorJSMalformed pins that EditorJS source that is not JSON is reported and renders nothing
func TestContent_Format_EditorJSMalformed(t *testing.T) {

	capture := captureReports(t)
	service := editorJSContent()

	content := service.New(model.ContentFormatEditorJS, "this is not json")

	require.Equal(t, "", content.HTML)
	require.Equal(t, "this is not json", content.Raw)
	require.Len(t, capture.reported(), 1)
}

// TestContent_Format_EditorJSUnknownBlock pins that a block type with no handler is reported and renders nothing
func TestContent_Format_EditorJSUnknownBlock(t *testing.T) {

	capture := captureReports(t)
	service := editorJSContent()

	content := service.New(model.ContentFormatEditorJS, `{"blocks":[{"type":"no-such-block","data":{}}]}`)

	require.Equal(t, "", content.HTML)
	require.Len(t, capture.reported(), 1)
}

// TestContent_Format_Rerenders pins that Format replaces HTML left over from an earlier format
func TestContent_Format_Rerenders(t *testing.T) {

	service := editorJSContent()

	content := service.New(model.ContentFormatHTML, "<p>first</p>")
	require.Equal(t, "<p>first</p>", content.HTML)

	content.Format = "NOT-A-FORMAT"
	service.Format(&content)
	require.Equal(t, "", content.HTML)
}

// TestContent_FormatByExtension pins the format each file extension selects
func TestContent_FormatByExtension(t *testing.T) {

	service := editorJSContent()

	// check compares the format chosen for one extension
	check := func(name string, extension string, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, service.FormatByExtension(extension))
		})
	}

	check("md is Markdown", "md", model.ContentFormatMarkdown)
	check("json is EditorJS", "json", model.ContentFormatEditorJS)
	check("html is HTML", "html", model.ContentFormatHTML)
	check("an empty extension is HTML", "", model.ContentFormatHTML)
	check("an unknown extension is HTML", "docx", model.ContentFormatHTML)
	check("upper case is not recognized", "MD", model.ContentFormatHTML)
	check("a leading dot is not recognized", ".md", model.ContentFormatHTML)
	check("surrounding space is not recognized", " md ", model.ContentFormatHTML)
}

// TestContent_NewByExtension pins that the extension chooses the format and the content is rendered with it
func TestContent_NewByExtension(t *testing.T) {

	service := editorJSContent()

	markdownContent := service.NewByExtension("md", "**bold**")
	require.Equal(t, model.ContentFormatMarkdown, markdownContent.Format)
	require.Contains(t, markdownContent.HTML, "<strong>bold</strong>")

	editorContent := service.NewByExtension("json", `{"blocks":[{"type":"paragraph","data":{"text":"hello"}}]}`)
	require.Equal(t, model.ContentFormatEditorJS, editorContent.Format)
	require.Contains(t, editorContent.HTML, "hello")

	htmlContent := service.NewByExtension("txt", "<p>**plain**</p>")
	require.Equal(t, model.ContentFormatHTML, htmlContent.Format)
	require.Equal(t, "<p>**plain**</p>", htmlContent.HTML)
}

// TestContent_ApplyLinks pins how bare URLs in rendered HTML are wrapped in links
func TestContent_ApplyLinks(t *testing.T) {

	service := &Content{}

	// check runs ApplyLinks over one HTML value and compares the result
	check := func(name string, html string, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			content := model.Content{HTML: html}
			service.ApplyLinks(&content)
			require.Equal(t, expected, content.HTML)
		})
	}

	check("empty HTML stays empty", "", "")
	check("text with no URL is unchanged", "nothing to see", "nothing to see")
	check("a scheme other than http is unchanged", "ftp://example.com/file", "ftp://example.com/file")

	check("an https URL is linked",
		"see https://example.com/page now",
		`see <a href="https://example.com/page" target="_blank" rel="noopener noreferrer">https://example.com/page</a> now`)

	check("an http URL is linked",
		"http://example.com",
		`<a href="http://example.com" target="_blank" rel="noopener noreferrer">http://example.com</a>`)

	check("two URLs are each linked",
		"http://a.example https://b.example",
		`<a href="http://a.example" target="_blank" rel="noopener noreferrer">http://a.example</a> <a href="https://b.example" target="_blank" rel="noopener noreferrer">https://b.example</a>`)

	// The match runs to the next whitespace, so a closing tag that touches the URL is swallowed.
	// This looks wrong: the link's href and its text both end in "</p>".
	check("a URL that touches a closing tag takes the tag with it",
		"<p>https://example.com</p>",
		`<p><a href="https://example.com</p>" target="_blank" rel="noopener noreferrer">https://example.com</p></a>`)

	// A URL that is already a link is wrapped a second time, which also looks wrong.
	check("an existing link is wrapped again",
		`<a href="https://example.com">x</a>`,
		`<a href="<a href="https://example.com">x</a>" target="_blank" rel="noopener noreferrer">https://example.com">x</a></a>`)
}

// FuzzContent_Format checks that no format panics on any source, and that the result never contains a script element
func FuzzContent_Format(f *testing.F) {

	for _, format := range []string{model.ContentFormatHTML, model.ContentFormatMarkdown, model.ContentFormatText, model.ContentFormatEditorJS, "", "NOT-A-FORMAT"} {
		f.Add(format, "")
		f.Add(format, "<script>alert(1)</script>")
		f.Add(format, "# Title\n\n**bold** https://example.com")
		f.Add(format, `{"blocks":[{"type":"paragraph","data":{"text":"hello"}}]}`)
		f.Add(format, "one\r\n\r\ntwo\xff\xfe")
	}

	service := editorJSContent()

	f.Fuzz(func(t *testing.T, format string, raw string) {

		content := service.New(format, raw)

		require.Equal(t, format, content.Format)
		require.Equal(t, raw, content.Raw)
		require.NotContains(t, strings.ToLower(content.HTML), "<script")
	})
}

// FuzzContent_ApplyLinks checks that linking never panics and never loses the text it was given
func FuzzContent_ApplyLinks(f *testing.F) {

	f.Add("")
	f.Add("see https://example.com/page now")
	f.Add("<p>https://example.com</p>")
	f.Add("http://")
	f.Add("https://\xff\xfe")

	service := &Content{}

	f.Fuzz(func(t *testing.T, html string) {

		content := model.Content{HTML: html}
		service.ApplyLinks(&content)

		require.GreaterOrEqual(t, len(content.HTML), len(html))

		if !strings.Contains(html, "http://") && !strings.Contains(html, "https://") {
			require.Equal(t, html, content.HTML)
		}
	})
}

// FuzzContent_ApplyTags checks that tagging never panics, and leaves empty content empty
func FuzzContent_ApplyTags(f *testing.F) {

	f.Add("<p>I like #cats</p>", "/search?q=", "cats")
	f.Add("", "/search?q=", "cats")
	f.Add("<p>#cats #Cats</p>", "", "")
	f.Add("<p>#\xff</p>", "/tags/", "\xff")

	service := &Content{}

	f.Fuzz(func(t *testing.T, html string, base string, tag string) {

		content := model.Content{HTML: html}
		service.ApplyTags(&content, base, []string{tag})

		if html == "" {
			require.Equal(t, "", content.HTML)
		}
	})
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
