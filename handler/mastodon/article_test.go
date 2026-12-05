package mastodon

import (
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// newTestArticle returns a published Markdown article with a title, summary, thumbnail, author and body.
func newTestArticle() model.Stream {

	stream := model.NewStream()
	stream.TemplateID = "article-markdown"
	stream.SocialRole = "Article"
	stream.URL = "https://example.com/6aa28844953fd4bd9bb5638e"
	stream.Label = "Why <Emissary> & friends"
	stream.Summary = "A short tour of the toolkit."
	stream.IconURL = "https://cdn.example.com/cover.png"
	stream.AttributedTo = model.PersonLink{Name: "Ben Pate", ProfileURL: "https://example.com/@ben"}
	stream.Content = model.NewHTMLContent("<h1>Why</h1><p>First paragraph with <b>bold</b> text &amp; more.</p>")

	return stream
}

// TestIsArticle covers both ways a stream is recognised as an article, and a short post that is not.
func TestIsArticle(t *testing.T) {

	article := newTestArticle()
	require.True(t, isArticle(&article))

	byTemplate := model.NewStream()
	byTemplate.TemplateID = "article-html"
	require.True(t, isArticle(&byTemplate))

	byRole := model.NewStream()
	byRole.SocialRole = "Article"
	require.True(t, isArticle(&byRole))

	post := model.NewStream()
	post.TemplateID = "outbox-message"
	post.SocialRole = "Note"
	require.False(t, isArticle(&post))
}

// TestApplyArticle_BuildsAPostAndACard checks the text, the escaping of the title, and every card field.
func TestApplyArticle_BuildsAPostAndACard(t *testing.T) {

	stream := newTestArticle()
	status := stream.Toot("https://example.com")

	require.Equal(t, "Why <Emissary> & friends", status.SpoilerText, "the plain conversion treats a label as a content warning")

	applyArticle(&status, &stream)

	require.Equal(t, "", status.SpoilerText)
	require.False(t, status.Sensitive)
	require.Equal(t, `<p><a href="https://example.com/6aa28844953fd4bd9bb5638e" rel="nofollow noopener noreferrer">Why &lt;Emissary&gt; &amp; friends</a></p><p>A short tour of the toolkit.</p>`, status.Content)

	card := status.Card
	require.NotNil(t, card)
	require.Equal(t, "https://example.com/6aa28844953fd4bd9bb5638e", card.URL)
	require.Equal(t, "Why <Emissary> & friends", card.Title, "the card holds plain text, not markup")
	require.Equal(t, "A short tour of the toolkit.", card.Description)
	require.Equal(t, "link", card.Type)
	require.Equal(t, "Ben Pate", card.AuthorName)
	require.Equal(t, "https://example.com/@ben", card.AuthorURL)
	require.Equal(t, "example.com", card.ProviderName)
	require.Equal(t, "https://example.com", card.ProviderURL)
	require.Equal(t, "https://cdn.example.com/cover.png", card.Image)
	require.Equal(t, status.CreatedAt, card.PublishedAt)
	require.Len(t, card.Authors, 1)
}

// TestApplyArticle_FallsBackWhenThePiecesAreMissing covers an article with no title, summary, thumbnail or author.
func TestApplyArticle_FallsBackWhenThePiecesAreMissing(t *testing.T) {

	stream := newTestArticle()
	stream.Label = ""
	stream.Summary = ""
	stream.IconURL = "not a web address"
	stream.AttributedTo = model.PersonLink{}

	status := stream.Toot("https://example.com")
	status.MediaAttachments = []object.MediaAttachment{
		{Type: "video", URL: "https://cdn.example.com/clip.mp4"},
		{Type: "image", URL: "https://cdn.example.com/first.png"},
	}

	applyArticle(&status, &stream)

	require.Equal(t, "Untitled article", status.Card.Title)
	require.Equal(t, "Why First paragraph with bold text & more.", status.Card.Description, "the teaser is the start of the body, as plain text")
	require.Equal(t, "https://cdn.example.com/first.png", status.Card.Image, "the first uploaded image stands in for a missing thumbnail")
	require.Empty(t, status.Card.Authors)
}

// TestArticleTeaser_ShortensLongText confirms a long body is cut with an ellipsis, counting characters not bytes.
func TestArticleTeaser_ShortensLongText(t *testing.T) {

	stream := newTestArticle()
	stream.Summary = ""
	stream.Content = model.NewHTMLContent("<p>" + strings.Repeat("é", 500) + "</p>")

	teaser := articleTeaser(&stream)

	require.Equal(t, articleExcerptLength, len([]rune(teaser)))
	require.True(t, strings.HasSuffix(teaser, "…"))
}

// TestWebURL confirms only an absolute http or https address with a host counts
func TestWebURL(t *testing.T) {

	for _, address := range []string{"https://example.com", "http://example.com/a?b#c", "https://127.0.0.1:8443/x", "http://[::1]/", "https://user:secret@example.com"} {
		require.True(t, webURL(address), address)
	}

	// The scheme check is exact, so an upper-case scheme only passes because url.Parse lowers it
	require.True(t, webURL("HTTPS://EXAMPLE.COM"))

	for _, address := range []string{
		"", "example.com", "//example.com/x", "/relative", "ftp://example.com", "javascript:alert(1)", "mailto:a@example.com",
		"https://", "http:///path", "https:example.com", " https://example.com", "http://[::1", "https://example.com/%zz", "data:text/html,x", "\x7f",
	} {
		require.False(t, webURL(address), "%q", address)
	}

	// url.Parse never returns a nil URL without an error, so webURL's nil check cannot be reached
}

// TestSetCardAuthor confirms an unnamed author is recorded but not listed
func TestSetCardAuthor(t *testing.T) {

	card := &object.PreviewCard{Authors: []object.PreviewCardAuthor{{Name: "stale"}}}

	setCardAuthor(card, "Alice", "https://example.com/@alice")
	require.Equal(t, "Alice", card.AuthorName)
	require.Equal(t, "https://example.com/@alice", card.AuthorURL)
	require.Equal(t, []object.PreviewCardAuthor{{Name: "Alice", URL: "https://example.com/@alice"}}, card.Authors, "the old list is replaced")

	setCardAuthor(card, "", "https://example.com/@nobody")
	require.Empty(t, card.AuthorName)
	require.Equal(t, "https://example.com/@nobody", card.AuthorURL, "the address is kept even with no name")
	require.Equal(t, []object.PreviewCardAuthor{}, card.Authors)
}

// TestArticleImage confirms the cover wins, then the first web image, and nothing else is used
func TestArticleImage(t *testing.T) {

	status := &object.Status{MediaAttachments: []object.MediaAttachment{
		{Type: "video", URL: "https://cdn.example.com/film.mp4"},
		{Type: "image", URL: "/relative.png"},
		{Type: "image", URL: "https://cdn.example.com/second.png"},
		{Type: "image", URL: "https://cdn.example.com/third.png"},
	}}

	require.Equal(t, "https://example.com/cover.png", articleImage(status, "https://example.com/cover.png"))
	require.Equal(t, "https://cdn.example.com/second.png", articleImage(status, ""), "videos and relative addresses are skipped")
	require.Equal(t, "https://cdn.example.com/second.png", articleImage(status, "/not-absolute.png"))
	require.Empty(t, articleImage(&object.Status{}, "javascript:alert(1)"))
	require.Empty(t, articleImage(&object.Status{}, ""))
}

// TestArticleCard confirms the provider comes from the article's address, when it has one
func TestArticleCard(t *testing.T) {

	status := &object.Status{CreatedAt: "2026-01-02T03:04:05.000Z"}

	card := articleCard(status, articleView{URL: "https://example.com:8443/article", Title: "Title", Teaser: "Teaser", ImageURL: "https://example.com/i.png", AuthorName: "Alice"})
	require.Equal(t, "link", card.Type)
	require.Equal(t, "example.com:8443", card.ProviderName)
	require.Equal(t, "https://example.com:8443", card.ProviderURL)
	require.Equal(t, "2026-01-02T03:04:05.000Z", card.PublishedAt)
	require.Equal(t, "https://example.com/i.png", card.Image)
	require.Equal(t, []object.PreviewCardAuthor{{Name: "Alice"}}, card.Authors)

	for _, address := range []string{"", "/relative", "http://[::1", "mailto:a@example.com"} {
		card = articleCard(status, articleView{URL: address})
		require.Empty(t, card.ProviderName, address)
		require.Empty(t, card.ProviderURL, address)
		require.Equal(t, address, card.URL)
		require.Equal(t, []object.PreviewCardAuthor{}, card.Authors)
	}
}

// TestPresentArticle confirms the title and address are escaped, and a content warning is cleared
func TestPresentArticle(t *testing.T) {

	status := &object.Status{SpoilerText: "warning", Sensitive: true, Content: "<p>old</p>"}

	presentArticle(status, articleView{URL: `https://example.com/?a="b"&c=<d>`, Title: `  <b>Bold</b> & "quoted"  `, Teaser: `1 < 2 & "so"`})

	require.Empty(t, status.SpoilerText)
	require.False(t, status.Sensitive)
	require.Equal(t,
		`<p><a href="https://example.com/?a=&#34;b&#34;&amp;c=&lt;d&gt;" rel="nofollow noopener noreferrer">&lt;b&gt;Bold&lt;/b&gt; &amp; &#34;quoted&#34;</a></p><p>1 &lt; 2 &amp; &#34;so&#34;</p>`,
		status.Content)
	require.Equal(t, `<b>Bold</b> & "quoted"`, status.Card.Title, "the card keeps the trimmed title unescaped")

	blank := &object.Status{}
	presentArticle(blank, articleView{Title: " \t\n "})
	require.Equal(t, `<p><a href="" rel="nofollow noopener noreferrer">Untitled article</a></p>`, blank.Content, "no teaser means no second paragraph")
	require.Equal(t, articleUntitled, blank.Card.Title)
}

// TestPlainText confirms markup is stripped, entities are decoded, and blocks stay apart
func TestPlainText(t *testing.T) {

	check := func(name string, markup string, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, plainText(markup))
		})
	}

	check("empty stays empty", "", "")
	check("whitespace collapses to nothing", " \t\r\n ", "")
	check("plain text is trimmed and collapsed", "  one \n\t two  ", "one two")
	check("neighbouring blocks stay apart", "<h1>Title</h1><p>Body</p><ul><li>a</li><li>b</li></ul>", "Title Body a b")
	check("a line break is a space", "one<br>two<BR/>three", "one two three")
	check("inline markup joins its neighbours", "<b>bo</b>ld <i>text</i>", "bold text")
	check("entities are decoded", "caf&eacute; &amp; &lt;cr&egrave;me&gt;", "café & <crème>")
	check("a table cell is a block", "<table><tr><td>a</td><th>b</th></tr></table>", "a b")
	check("a tag that only starts like a block is not one", "<pizza>one</pizza>two", "onetwo")
	check("script text is dropped", "before<script>alert(1)</script>after", "beforeafter")
}

// TestTruncateText confirms text is cut by characters, with the ellipsis inside the limit
func TestTruncateText(t *testing.T) {

	require.Equal(t, "hello", truncateText("hello", 5), "text that fits is untouched")
	require.Equal(t, "hell…", truncateText("hello!", 5))
	require.Equal(t, "héllo", truncateText("héllo", 5), "characters are counted, not bytes")
	require.Equal(t, "one…", truncateText("one two", 5), "the space before the cut is trimmed")
	require.Equal(t, "…", truncateText("hello", 1))
	require.Equal(t, "", truncateText("", 0))

	t.Run("BUG: a limit below one panics on text that does not fit", func(t *testing.T) {
		t.Skip("BUG: truncateText slices runes[:limit-1], which panics for a limit of zero with any text, and for a negative limit even with none (article.go:171); every caller passes 280")
		truncateText("hello", 0)
		truncateText("", -1)
	})
}

// TestTeaserOf confirms the summary wins, and the body stands in for a blank one
func TestTeaserOf(t *testing.T) {

	require.Equal(t, "The summary", teaserOf("<p>The summary</p>", "<p>The body</p>"))
	require.Equal(t, "The body", teaserOf(" <p> </p> ", "<p>The body</p>"), "a summary with no text counts as blank")
	require.Equal(t, "", teaserOf("", ""))
	require.Equal(t, articleExcerptLength, len([]rune(teaserOf(strings.Repeat("word ", 200), ""))))
}

// FuzzPlainText confirms any markup becomes collapsed text, and collapsing again changes nothing
func FuzzPlainText(f *testing.F) {

	for _, seed := range []string{"", "<p>one</p><p>two</p>", "caf&eacute; &amp; more", "<script>alert(1)</script>", "<<p>>", "\xff\xfe<br", "&#x0;&lt;p&gt;", "  a \n b  "} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, markup string) {

		text := plainText(markup)

		require.Equal(t, strings.Join(strings.Fields(text), " "), text, "the text is already collapsed")
		require.LessOrEqual(t, len([]rune(teaserOf(markup, markup))), articleExcerptLength)
	})
}

// FuzzTruncateText confirms the result never exceeds a positive limit, and short text is returned as-is
func FuzzTruncateText(f *testing.F) {

	f.Add("hello", 5)
	f.Add("héllo wörld", 3)
	f.Add("", 1)
	f.Add("\xff\xfe\xfd", 2)
	f.Add("one two", 5)

	f.Fuzz(func(t *testing.T, text string, limit int) {

		// A limit below one panics on long text; TestTruncateText records that as a skipped bug
		if limit < 1 || limit > 1<<16 {
			t.Skip()
		}

		result := truncateText(text, limit)
		require.LessOrEqual(t, utf8.RuneCountInString(result), limit)

		if utf8.RuneCountInString(text) <= limit {
			require.Equal(t, text, result)
		} else {
			require.True(t, strings.HasSuffix(result, "…"))
		}
	})
}

// FuzzWebURL confirms a web address always parses with a host and an http or https scheme
func FuzzWebURL(f *testing.F) {

	for _, seed := range []string{"https://example.com", "", "//x", "javascript:alert(1)", "http://[::1", "HTTP://X", "https://\x7f", "http:///x"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, address string) {

		if !webURL(address) {
			return
		}

		parsed, err := url.Parse(address)
		require.NoError(t, err)
		require.NotEmpty(t, parsed.Host)
		require.Contains(t, []string{"http", "https"}, parsed.Scheme)
	})
}
