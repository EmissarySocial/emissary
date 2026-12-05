package mastodon

import (
	"testing"

	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// TestAPIHashtag confirms which hashtag URLs are rewritten to "<origin>/tags/<name>" and which are left alone
func TestAPIHashtag(t *testing.T) {

	// check converts one #Cats URL and compares the result
	check := func(name string, tagURL string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			got := apiHashtag(object.StatusTag{Name: "Cats", URL: tagURL})
			require.Equal(t, object.StatusTag{Name: "Cats", URL: want}, got, "converting %q", tagURL)
		})
	}

	// Rewritten to the origin's /tags/ URL
	check("search URL", "https://example.com/search?q=%23Cats", "https://example.com/tags/Cats")
	check("name is not the last segment", "https://example.com/tags/Cats/feed", "https://example.com/tags/Cats")
	check("no tags segment", "https://example.com/hashtags/Cats", "https://example.com/tags/Cats")
	check("tags inside a longer segment", "https://example.com/mytags/Cats", "https://example.com/tags/Cats")
	check("scheme is kept", "http://example.com/Cats", "http://example.com/tags/Cats")
	check("port is kept", "https://example.com:8443/Cats", "https://example.com:8443/tags/Cats")
	check("userinfo is dropped", "https://user:secret@example.com/Cats", "https://example.com/tags/Cats")

	// Already Mastodon-shaped
	check("tags URL", "https://mastodon.social/tags/Cats", "https://mastodon.social/tags/Cats")
	check("name matches ignoring case", "https://mastodon.social/tags/cats", "https://mastodon.social/tags/cats")
	check("tags segment deeper in the path", "https://example.com/tags/x/Cats", "https://example.com/tags/x/Cats")

	// No origin to rewrite against
	check("relative tags URL", "/tags/Cats", "/tags/Cats")
	check("relative search URL", "/search?q=Cats", "/search?q=Cats")
	check("empty URL", "", "")

	// Cannot be parsed
	check("invalid escape", "https://example.com/%zz", "https://example.com/%zz")
	check("control character", "https://example.com/\x7f", "https://example.com/\x7f")
}

// TestAPIHashtags confirms every tag is converted in order without changing the input, and an empty list stays empty
func TestAPIHashtags(t *testing.T) {

	tags := []object.StatusTag{
		{Name: "Cats", URL: "https://example.com/search?q=Cats"},
		{Name: "Dogs", URL: "https://mastodon.social/tags/Dogs"},
	}

	require.Equal(t, []object.StatusTag{
		{Name: "Cats", URL: "https://example.com/tags/Cats"},
		{Name: "Dogs", URL: "https://mastodon.social/tags/Dogs"},
	}, apiHashtags(tags))

	require.Equal(t, "https://example.com/search?q=Cats", tags[0].URL, "the input slice must not change")
	require.Equal(t, []object.StatusTag{}, apiHashtags(nil))
}

// TestMarkHashtagLinks confirms anchors whose text is one of the status's hashtags get Mastodon's markup
func TestMarkHashtagLinks(t *testing.T) {

	tags := []object.StatusTag{
		{Name: "Cats", URL: "https://example.com/tags/Cats"},
		{Name: "Dogs", URL: "https://example.com/tags/Dogs"},
		{Name: "NoLink", URL: ""},
	}

	// check converts one piece of content and compares the result
	check := func(name string, content string, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, markHashtagLinks(content, tags))
		})
	}

	// same confirms the content comes back byte for byte
	same := func(name string, content string) {
		t.Helper()
		check(name, content, content)
	}

	check("an old search link is rewritten",
		`<p>I like <a href="https://example.com/search?q=%23Cats">#Cats</a></p>`,
		`<p>I like <a href="https://example.com/tags/Cats" class="mention hashtag" rel="tag">#Cats</a></p>`)

	// The HTML parser hands back several attributes in name order, so the output is in that order too
	check("existing attributes are replaced, and others are kept",
		`<a class="old" rel="nofollow" target="_blank" href="/x">#Cats</a>`,
		`<a class="mention hashtag" href="https://example.com/tags/Cats" rel="tag" target="_blank">#Cats</a>`)

	check("the tag name matches in any letter case",
		`<a href="/x">#cATS</a>`,
		`<a href="https://example.com/tags/Cats" class="mention hashtag" rel="tag">#cATS</a>`)

	check("text split across child elements still matches",
		`<a href="/x">#<span>Cats</span></a>`,
		`<a href="https://example.com/tags/Cats" class="mention hashtag" rel="tag">#<span>Cats</span></a>`)

	check("whitespace around the text is ignored",
		`<a href="/x">  #Dogs
</a>`,
		`<a href="https://example.com/tags/Dogs" class="mention hashtag" rel="tag">  #Dogs
</a>`)

	check("a right link with the wrong class is fixed",
		`<a href="https://example.com/tags/Cats" class="mention">#Cats</a>`,
		`<a class="mention hashtag" href="https://example.com/tags/Cats" rel="tag">#Cats</a>`)

	check("every hashtag anchor is fixed, at any depth",
		`<div><p><a href="/a">#Cats</a></p><ul><li><a href="/b">#Dogs</a></li></ul></div>`,
		`<div><p><a href="https://example.com/tags/Cats" class="mention hashtag" rel="tag">#Cats</a></p><ul><li><a href="https://example.com/tags/Dogs" class="mention hashtag" rel="tag">#Dogs</a></li></ul></div>`)

	// A change re-renders the whole fragment, which normalizes the rest of the markup too
	check("other markup is normalized when anything changes",
		`<P>caf&eacute; <br><a href=/x>#Cats</a>`,
		`<p>café <br/><a href="https://example.com/tags/Cats" class="mention hashtag" rel="tag">#Cats</a></p>`)

	same("an anchor that is already right is left alone", `<p><a href="https://example.com/tags/Cats" class="mention hashtag" rel="tag">#Cats</a></p>`)
	same("a hashtag class among others is enough", `<a href="https://example.com/tags/Cats" class="u-url hashtag big">#Cats</a>`)
	same("a hashtag the status does not carry is left alone", `<a href="/x">#Birds</a>`)
	same("a tag with no URL is left alone", `<a href="/x">#NoLink</a>`)
	same("an anchor with other text is left alone", `<a href="/x">Cats</a>`)
	same("an anchor with more than the hashtag is left alone", `<a href="/x">#Cats rule</a>`)
	same("a bare number sign is left alone", `<a href="/x">#</a>`)
	same("a hashtag outside an anchor is left alone", `<p>#Cats</p>`)
	same("unchanged content keeps its sloppy markup", `<P>caf&eacute; <br>#Cats`)
	same("empty content stays empty", ``)
	same("plain text is left alone", `no markup at all`)
	same("invalid UTF-8 is left alone when nothing matches", "<a href=\"/x\">#\xff</a>")

	t.Run("no tags means no work", func(t *testing.T) {
		content := `<a href="/x">#Cats</a>`
		require.Equal(t, content, markHashtagLinks(content, nil))
		require.Equal(t, content, markHashtagLinks(content, []object.StatusTag{}))
	})

	t.Run("a later tag of the same name wins", func(t *testing.T) {
		duplicate := []object.StatusTag{{Name: "Cats", URL: "https://one.example/tags/Cats"}, {Name: "CATS", URL: "https://two.example/tags/CATS"}}
		require.Equal(t, `<a href="https://two.example/tags/CATS" class="mention hashtag" rel="tag">#Cats</a>`, markHashtagLinks(`<a href="/x">#Cats</a>`, duplicate))
	})

	t.Run("a tag URL is escaped as an attribute", func(t *testing.T) {
		hostile := []object.StatusTag{{Name: "Cats", URL: `https://example.com/"><script>alert(1)</script>`}}
		result := markHashtagLinks(`<a href="/x">#Cats</a>`, hostile)
		require.NotContains(t, result, "<script>")
		require.Contains(t, result, "&#34;&gt;&lt;script&gt;")
	})

	t.Run("converting twice changes nothing more", func(t *testing.T) {
		once := markHashtagLinks(`<p><a href="/x">#Cats</a> and <a href="/y">#Dogs</a></p>`, tags)
		require.Equal(t, once, markHashtagLinks(once, tags))
	})
}

// TestAPIHashtagURL confirms the Mastodon tag address is built from any origin and escapes the name
func TestAPIHashtagURL(t *testing.T) {

	require.Equal(t, "https://example.com/tags/Cats", apiHashtagURL("https://example.com", "Cats"))
	require.Equal(t, "https://example.com/tags/Cats", apiHashtagURL("https://example.com/", "Cats"), "one trailing slash is dropped")
	require.Equal(t, "https://example.com//tags/Cats", apiHashtagURL("https://example.com//", "Cats"), "only one")
	require.Equal(t, "/tags/Cats", apiHashtagURL("", "Cats"))
	require.Equal(t, "https://example.com/tags/", apiHashtagURL("https://example.com", ""))
	require.Equal(t, "https://example.com/tags/a%2Fb%20c%3F%23", apiHashtagURL("https://example.com", "a/b c?#"))
	require.Equal(t, "https://example.com/tags/%E7%8C%AB", apiHashtagURL("https://example.com", "猫"))
	require.Equal(t, "https://example.com/tags/%FF", apiHashtagURL("https://example.com", "\xff"))
}

// TestIsAPIHashtagPath confirms a path is Mastodon-shaped only when it ends in the name and has a "tags" segment
func TestIsAPIHashtagPath(t *testing.T) {

	require.True(t, isAPIHashtagPath("/tags/Cats", "Cats"))
	require.True(t, isAPIHashtagPath("/tags/cats", "CATS"))
	require.True(t, isAPIHashtagPath("/tags/Cats/", "Cats"), "a trailing slash is ignored")
	require.True(t, isAPIHashtagPath("tags/Cats", "Cats"))
	require.True(t, isAPIHashtagPath("/tags", "tags"), "a tag named tags is its own segment")

	require.False(t, isAPIHashtagPath("/tags/Cats", "Dogs"))
	require.False(t, isAPIHashtagPath("/Tags/Cats", "Cats"), "the tags segment is case sensitive")
	require.False(t, isAPIHashtagPath("/hashtags/Cats", "Cats"))
	require.False(t, isAPIHashtagPath("", "Cats"))
	require.False(t, isAPIHashtagPath("/tags/", ""))
	require.False(t, isAPIHashtagPath("", ""), "an empty path has the base \".\"")
	require.False(t, isAPIHashtagPath("/", "/"))
}

// TestAnchorHelpers covers the node helpers on trees built by hand
func TestAnchorHelpers(t *testing.T) {

	text := &html.Node{Type: html.TextNode, Data: "#Cats"}
	comment := &html.Node{Type: html.CommentNode, Data: "hidden"}
	anchor := &html.Node{Type: html.ElementNode, Data: "a", DataAtom: atom.A, Attr: []html.Attribute{{Key: "href", Val: "/x"}, {Key: "href", Val: "/second"}}}
	anchor.AppendChild(text)
	anchor.AppendChild(comment)

	t.Run("anchorText joins the text nodes and skips everything else", func(t *testing.T) {
		require.Equal(t, "#Cats", anchorText(anchor))
		require.Equal(t, "#Cats", anchorText(text))
		require.Empty(t, anchorText(comment), "a comment has no children, so it has no text")
		require.Empty(t, anchorText(&html.Node{Type: html.ElementNode, Data: "br", DataAtom: atom.Br}))
	})

	t.Run("anchorAttribute returns the first match, or reports false", func(t *testing.T) {
		value, found := anchorAttribute(anchor, "href")
		require.True(t, found)
		require.Equal(t, "/x", value)

		value, found = anchorAttribute(anchor, "HREF")
		require.False(t, found, "attribute names are matched exactly")
		require.Empty(t, value)

		_, found = anchorAttribute(text, "href")
		require.False(t, found)
	})

	t.Run("setAnchorAttribute replaces the first match or appends", func(t *testing.T) {
		setAnchorAttribute(anchor, "href", "/new")
		require.Equal(t, []html.Attribute{{Key: "href", Val: "/new"}, {Key: "href", Val: "/second"}}, anchor.Attr)

		setAnchorAttribute(anchor, "rel", "tag")
		require.Equal(t, html.Attribute{Key: "rel", Val: "tag"}, anchor.Attr[2])

		bare := &html.Node{Type: html.ElementNode, Data: "a", DataAtom: atom.A}
		setAnchorAttribute(bare, "class", "")
		require.Equal(t, []html.Attribute{{Key: "class", Val: ""}}, bare.Attr)
	})

	t.Run("markHashtagAnchors ignores an element that only looks like an anchor", func(t *testing.T) {
		fake := &html.Node{Type: html.ElementNode, Data: "a"}
		fake.AppendChild(&html.Node{Type: html.TextNode, Data: "#Cats"})
		require.False(t, markHashtagAnchors(fake, map[string]string{"cats": "https://example.com/tags/Cats"}))
		require.Empty(t, fake.Attr)

		require.False(t, markHashtagAnchors(anchor, nil), "a nil map matches nothing")
		require.True(t, markHashtagAnchors(anchor, map[string]string{"cats": "https://example.com/tags/Cats"}))
	})
}

// FuzzMarkHashtagLinks confirms any content survives, is stable once converted, and is untouched without tags
func FuzzMarkHashtagLinks(f *testing.F) {

	f.Add(`<p>I like <a href="https://example.com/search?q=%23Cats">#Cats</a></p>`, "Cats", "https://example.com/tags/Cats")
	f.Add(`<a href="/x">#<span>Cats</span></a>`, "cats", "")
	f.Add(`<P>caf&eacute; <br>#Cats`, "Cats", "https://example.com/tags/Cats")
	f.Add("<a href=\"/x\">#\xff</a>", "\xff", "x")
	f.Add(`<a><a><a>#a</a>`, "a", `"><script>`)
	f.Add(``, ``, ``)
	f.Add(`<table><a>#t</a><tr><td>`, "t", "u")

	f.Fuzz(func(t *testing.T, content string, name string, tagURL string) {

		tags := []object.StatusTag{{Name: name, URL: tagURL}}
		once := markHashtagLinks(content, tags)

		require.Equal(t, content, markHashtagLinks(content, nil), "no tags means no change")

		// RULE: the first pass may re-nest sloppy markup, so only a second pass is held to "no change"
		twice := markHashtagLinks(once, tags)
		require.Equal(t, twice, markHashtagLinks(twice, tags))
	})
}

// FuzzAPIHashtag confirms any tag keeps its name, and a rewritten URL is already in its final shape
func FuzzAPIHashtag(f *testing.F) {

	f.Add("Cats", "https://example.com/search?q=%23Cats")
	f.Add("Cats", "/tags/Cats")
	f.Add("", "")
	f.Add("a/b", "https://example.com/%zz")
	f.Add("\xff", "https://user:secret@example.com:8443/x")
	f.Add("..", "https://example.com/tags/..")

	f.Fuzz(func(t *testing.T, name string, tagURL string) {

		tag := object.StatusTag{Name: name, URL: tagURL}
		result := apiHashtag(tag)

		require.Equal(t, name, result.Name)

		if result.URL != tagURL {
			require.Contains(t, result.URL, "/tags/")
		}

		require.Equal(t, []object.StatusTag{result}, apiHashtags([]object.StatusTag{tag}))
	})
}
