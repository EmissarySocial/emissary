package service

import (
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestTextToHTML covers paragraphs, line breaks, escaping, and empty text
func TestTextToHTML(t *testing.T) {

	require.Equal(t, "<p>hello</p>", textToHTML("hello"))
	require.Equal(t, "<p>one<br>two</p>", textToHTML("one\ntwo"))
	require.Equal(t, "<p>first</p><p>second</p>", textToHTML("first\n\nsecond"))
	require.Equal(t, "<p>first</p><p>second</p>", textToHTML("first\r\n\r\n\r\nsecond\n"))
	require.Equal(t, "<p>&lt;b&gt;not bold&lt;/b&gt; &amp; more</p>", textToHTML("<b>not bold</b> & more"))
	require.Equal(t, "", textToHTML("  \n "))
}

// TestContent_TextFormat confirms TEXT content keeps the author's text as its source and renders safe HTML
func TestContent_TextFormat(t *testing.T) {

	service := Content{}
	content := service.New(model.ContentFormatText, "@bob hi\n\n<script>alert(1)</script>")

	require.Equal(t, model.ContentFormatText, content.Format)
	require.Equal(t, "@bob hi\n\n<script>alert(1)</script>", content.Raw, "the source is what the author typed")
	require.Equal(t, "<p>@bob hi</p><p>&lt;script&gt;alert(1)&lt;/script&gt;</p>", content.HTML)
}

// TestTextToHTML_EdgeCases covers the inputs that TestTextToHTML leaves out
func TestTextToHTML_EdgeCases(t *testing.T) {

	// check defines one text and the HTML it becomes
	check := func(name string, text string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, textToHTML(text))
		})
	}

	check("empty text renders nothing", "", "")
	check("only line breaks render nothing", "\n\n\n\n", "")
	check("only Windows line breaks render nothing", "\r\n\r\n", "")
	check("four line breaks leave no empty paragraph", "a\n\n\n\nb", "<p>a</p><p>b</p>")
	check("a paragraph of spaces is dropped", "a\n\n   \n\nb", "<p>a</p><p>b</p>")
	check("three line breaks keep the third as a break", "a\n\n\nb", "<p>a</p><p>b</p>")
	check("quotes are escaped", `"double" 'single'`, "<p>&quot;double&quot; &#39;single&#39;</p>")
	check("an entity is escaped again", "&amp;", "<p>&amp;amp;</p>")
	check("a paragraph tag in the text is escaped", "<p>x</p>", "<p>&lt;p&gt;x&lt;/p&gt;</p>")
	check("unicode is kept", "héllo 世界 🎉", "<p>héllo 世界 🎉</p>")
	check("a lone carriage return is trimmed from the end", "old mac\r", "<p>old mac</p>")
	check("a null byte is kept", "a\x00b", "<p>a\x00b</p>")
	check("invalid UTF-8 is kept", "a\xffb", "<p>a\xffb</p>")
}

// FuzzTextToHTML verifies that any text renders as balanced, escaped paragraphs
func FuzzTextToHTML(f *testing.F) {

	for _, seed := range []string{"", "hello", "one\ntwo", "first\n\nsecond", "a\n\n\n\nb", "<b>x</b> & y", "\r\n\r\n", "a\xffb", "<p>x</p>", "  \n "} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, text string) {

		result := textToHTML(text)

		// Text with nothing but whitespace renders nothing, and all other text renders something
		if strings.TrimSpace(text) == "" {
			require.Empty(t, result)
			return
		}

		// Every paragraph opens and closes, and no other tag survives
		require.True(t, strings.HasPrefix(result, "<p>"), result)
		require.True(t, strings.HasSuffix(result, "</p>"), result)
		require.Equal(t, strings.Count(result, "<p>"), strings.Count(result, "</p>"))

		stripped := strings.NewReplacer("<p>", "", "</p>", "", "<br>", "").Replace(result)
		require.NotContains(t, stripped, "<")
		require.NotContains(t, stripped, ">")
	})
}
