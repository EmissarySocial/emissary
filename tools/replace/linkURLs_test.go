package replace

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// TestLinkURLs links URLs in text, and copies everything else as it was written
func TestLinkURLs(t *testing.T) {

	nbsp := string(rune(0xA0))

	// check runs one input, and expects exactly this output
	check := func(name string, input string, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, LinkURLs(input), "input %q", input)
		})
	}

	// unchanged runs one input, and expects it back byte for byte
	unchanged := func(name string, input string) {
		t.Helper()
		check(name, input, input)
	}

	// Nothing to link
	unchanged("empty", "")
	unchanged("plain text", "Come with me if you want to live.")
	unchanged("entities in text without a URL", "Sarah &amp; John &lt;3")
	unchanged("scheme with no host", "see http:// and https:// there")
	unchanged("uppercase scheme", "HTTPS://EXAMPLE.COM")

	// Plain URLs
	check("one URL", "see https://example.com", `see <a href="https://example.com">https://example.com</a>`)
	check("http URL", "http://example.com/a", `<a href="http://example.com/a">http://example.com/a</a>`)
	check("two URLs", "https://a.example and https://b.example", `<a href="https://a.example">https://a.example</a> and <a href="https://b.example">https://b.example</a>`)
	check("inside a paragraph", "<p>see https://example.com/page</p>", `<p>see <a href="https://example.com/page">https://example.com/page</a></p>`)

	// The end of a URL
	check("sentence period", "<p>see https://example.com/page.</p>", `<p>see <a href="https://example.com/page">https://example.com/page</a>.</p>`)
	check("trailing punctuation run", "really https://example.com?!", `really <a href="https://example.com">https://example.com</a>?!`)
	check("line break", "https://example.com<br>next", `<a href="https://example.com">https://example.com</a><br>next`)
	check("unbalanced parenthesis", "(see https://example.com)", `(see <a href="https://example.com">https://example.com</a>)`)
	check("balanced parenthesis", "https://en.wikipedia.org/wiki/Go_(language)", `<a href="https://en.wikipedia.org/wiki/Go_(language)">https://en.wikipedia.org/wiki/Go_(language)</a>`)
	check("quoted", "&#34;https://example.com&#34;", `&#34;<a href="https://example.com">https://example.com</a>&#34;`)
	check("single quoted", "'https://example.com'", `&#39;<a href="https://example.com">https://example.com</a>&#39;`)
	check("angle brackets", "&lt;https://example.com&gt;", `&lt;<a href="https://example.com">https://example.com</a>&gt;`)
	check("non-breaking space entity", "https://example.com&nbsp;next", `<a href="https://example.com">https://example.com</a>`+nbsp+`next`)
	check("non-breaking space character", "https://example.com"+nbsp+"next", `<a href="https://example.com">https://example.com</a>`+nbsp+`next`)
	check("scheme followed by punctuation", "see https://.", "see https://.")

	// Entities inside a URL
	check("ampersand in query", "https://example.com/?a=1&amp;b=2", `<a href="https://example.com/?a=1&amp;b=2">https://example.com/?a=1&amp;b=2</a>`)
	check("bare ampersand in query", "https://example.com/?a=1&b=2", `<a href="https://example.com/?a=1&amp;b=2">https://example.com/?a=1&amp;b=2</a>`)

	// Tags and attributes are never touched
	unchanged("image source", `<img src="https://a.example/x/onerror=alert(document.domain)//">`)
	unchanged("image with text after", `<p>see <img src="https://cdn.example/cat.png" alt="cat"> here</p>`)
	unchanged("link title", `<span title="https://example.com">x</span>`)
	unchanged("unquoted attribute", `<img src=https://example.com/x.png>`)
	unchanged("comment", `<!-- https://example.com -->`)

	// Text that is already a link, or not markup at all
	unchanged("inside an anchor", `<a href="https://example.com">https://example.com</a>`)
	unchanged("inside an uppercase anchor", `<A HREF="/x">https://example.com</A>`)
	unchanged("inside nested markup in an anchor", `<a href="/x"><b>https://example.com</b></a>`)
	unchanged("self-closing anchor", `<a/>https://example.com`)
	unchanged("script", `<script>var u = "https://example.com";</script>`)
	unchanged("style", `<style>a { background: url(https://example.com/x.png) }</style>`)
	unchanged("textarea", `<textarea>https://example.com</textarea>`)
	unchanged("title", `<title>https://example.com</title>`)
	unchanged("iframe body", `<iframe src="https://example.com">https://example.com</iframe>`)

	// Linking resumes once the element closes
	check("after an anchor", `<a href="/x">x</a> https://example.com`, `<a href="/x">x</a> <a href="https://example.com">https://example.com</a>`)
	check("after a script", `<script>x</script>https://example.com`, `<script>x</script><a href="https://example.com">https://example.com</a>`)
	check("stray closing anchor", `</a>https://example.com`, `</a><a href="https://example.com">https://example.com</a>`)

	// Malformed input
	check("unfinished tag at the end", `https://example.com <img src="`, `<a href="https://example.com">https://example.com</a> <img src="`)
	check("text that looks like a tag", `a < https://example.com`, `a &lt; <a href="https://example.com">https://example.com</a>`)
	check("multibyte text", "héllo https://example.com/ünïcode wörld", `héllo <a href="https://example.com/ünïcode">https://example.com/ünïcode</a> wörld`)
}

// TestLinkURLs_Idempotent confirms that a second pass changes nothing
func TestLinkURLs_Idempotent(t *testing.T) {

	for _, input := range []string{
		"see https://example.com",
		"<p>see https://example.com/page.</p>",
		"https://example.com/?a=1&amp;b=2",
		`<p>see <img src="https://cdn.example/cat.png" alt="cat"> and https://example.com/page.</p>`,
		"a < https://example.com\r\nnext",
	} {
		once := LinkURLs(input)
		require.Equal(t, once, LinkURLs(once), "input %q", input)
	}
}

// TestLinkURLs_AttributeBreakout confirms that a URL in an attribute adds no attribute to its tag
func TestLinkURLs_AttributeBreakout(t *testing.T) {

	input := `<img src="https://a.example/x/onerror=alert(document.domain)//">`
	requireTagsUnchanged(t, input, LinkURLs(input))
}

// FuzzLinkURLs confirms that LinkURLs never changes a tag, adds only plain links, and is stable
func FuzzLinkURLs(f *testing.F) {

	for _, seed := range []string{
		"",
		"see https://example.com.",
		`<img src="https://a.example/x/onerror=alert(document.domain)//">`,
		`<p>see <img src="https://cdn.example/cat.png" alt="cat"> and https://example.com/page.</p>`,
		`<a href="/x">https://example.com</a> https://example.com`,
		`<script>https://example.com</script>https://example.com`,
		`<a/>https://example.com</a>https://example.com`,
		"&lt;https://example.com&gt; &#34;https://example.com&#34;",
		`https://example.com <img src="`,
		"https://example.com/(a)b)",
		"<plaintext>https://example.com",
		"<!-- https://example.com --> https://example.com",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, input string) {

		output := LinkURLs(input)

		requireTagsUnchanged(t, input, output)
		require.Equal(t, output, LinkURLs(output), "a second pass changes nothing")
	})
}

// requireTagsUnchanged fails unless every token in the output that is not text is one from the input,
// in the same order, apart from anchors that hold only an http or https href
func requireTagsUnchanged(t *testing.T, input string, output string) {

	t.Helper()

	inputAnchors := make(map[string]bool)
	inputTags := make([]string, 0)

	for token := range tokens(input) {
		if token.DataAtom == atom.A {
			inputAnchors[token.String()] = true
			continue
		}
		inputTags = append(inputTags, token.String())
	}

	outputTags := make([]string, 0)

	for token := range tokens(output) {

		if token.DataAtom != atom.A {
			outputTags = append(outputTags, token.String())
			continue
		}

		// An anchor that the input held, or a closing tag, is not new
		if inputAnchors[token.String()] || (token.Type == html.EndTagToken) {
			continue
		}

		// A new anchor holds one http or https href and nothing else
		require.Len(t, token.Attr, 1, "added anchor %q", token.String())
		require.Equal(t, "href", token.Attr[0].Key, "added anchor %q", token.String())
		require.Regexp(t, `^https?://`, token.Attr[0].Val, "added anchor %q", token.String())
	}

	require.Equal(t, inputTags, outputTags, "every tag but the added anchors is unchanged")
}

// tokens yields each token of an HTML document that is not text
func tokens(document string) func(func(html.Token) bool) {

	return func(yield func(html.Token) bool) {

		tokenizer := html.NewTokenizer(strings.NewReader(document))

		for {

			tokenType := tokenizer.Next()

			if tokenType == html.ErrorToken {
				return
			}

			if tokenType == html.TextToken {
				continue
			}

			if !yield(tokenizer.Token()) {
				return
			}
		}
	}
}
