package mastodon

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// TestFirstCardLink confirms the card comes from the first ordinary web link, as Mastodon picks it
func TestFirstCardLink(t *testing.T) {

	status := func(content string) *object.Status {
		return &object.Status{
			URL:     "https://remote.example/@alice/1",
			URI:     "https://remote.example/users/alice/statuses/1",
			Content: content,
		}
	}

	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"plain link", `<p>Read <a href="https://news.example/story">this</a></p>`, "https://news.example/story"},
		{"first of two", `<p><a href="https://one.example/">one</a> <a href="https://two.example/">two</a></p>`, "https://one.example/"},
		{"Mastodon's split link text", `<p><a href="https://news.example/story" rel="nofollow noopener"><span class="invisible">https://</span><span>news.example/story</span></a></p>`, "https://news.example/story"},
		{"mention skipped", `<p><a href="https://remote.example/@bob" class="u-url mention">@<span>bob</span></a> <a href="https://news.example/">news</a></p>`, "https://news.example/"},
		{"hashtag skipped", `<p><a href="https://remote.example/tags/go" class="mention hashtag" rel="tag">#<span>go</span></a></p>`, ""},
		{"unmarked hashtag skipped", `<p><a href="https://remote.example/tags/go">#go</a></p>`, ""},
		{"rel tag skipped", `<p><a href="https://remote.example/tags/go" rel="tag">go</a></p>`, ""},
		{"link to the post itself", `<p><a href="https://remote.example/@alice/1">permalink</a></p>`, ""},
		{"not a web link", `<p><a href="mailto:alice@remote.example">mail</a> <a href="javascript:alert(1)">x</a></p>`, ""},
		{"relative link", `<p><a href="/about">about</a></p>`, ""},
		{"no links", `<p>Just words</p>`, ""},
		{"empty", ``, ""},
	}

	for _, test := range cases {
		require.Equal(t, test.want, firstCardLink(status(test.content)), test.name)
	}
}

// m2CardStatus returns a post with the given HTML, whose own addresses are on remote.example
func m2CardStatus(content string) *object.Status {
	return &object.Status{
		URL:     "https://remote.example/@alice/1",
		URI:     "https://remote.example/users/alice/statuses/1",
		Content: content,
	}
}

// TestFirstCardLink_Markup covers broken, nested, and unusual anchor markup
func TestFirstCardLink_Markup(t *testing.T) {

	check := func(name string, content string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, firstCardLink(m2CardStatus(content)))
		})
	}

	check("upper case tags and attributes are read", `<A HREF="https://news.example/a">a</A>`, "https://news.example/a")
	check("spaces around the address are trimmed", `<a href="  https://news.example/a  ">a</a>`, "https://news.example/a")
	check("an unquoted address is read", `<a href=https://news.example/a>a</a>`, "https://news.example/a")
	check("an anchor that never closes yields nothing", `<p><a href="https://news.example/a">never closed`, "")
	check("a self-closing anchor is ignored", `<a href="https://news.example/a"/> <a href="https://news.example/b">b</a>`, "https://news.example/b")
	check("a closing tag with no opening is ignored", `</a><a href="https://news.example/a">a</a>`, "https://news.example/a")
	check("an anchor with no address is skipped", `<a>nothing</a> <a href="https://news.example/b">b</a>`, "https://news.example/b")
	check("an empty address is skipped", `<a href="">nothing</a>`, "")
	check("an anchor with no text can be a card", `<a href="https://news.example/a"></a>`, "https://news.example/a")
	check("the first of two addresses on one anchor wins", `<a href="https://one.example/" href="https://two.example/">x</a>`, "https://one.example/")
	check("an anchor opened inside another replaces it", `<a href="https://one.example/">one <a href="https://two.example/">two</a></a>`, "https://two.example/")
	check("a mention's text does not leak into the next anchor", `<a href="https://remote.example/@bob">@bob</a><a href="https://news.example/a">news</a>`, "https://news.example/a")
	check("text before the anchor is not its text", `@ <a href="https://news.example/a">news</a>`, "https://news.example/a")
	check("text split across child tags still starts with a hashtag sign", `<a href="https://remote.example/tags/go"><span>#</span><b>go</b></a>`, "")
	check("spaces before the at sign are trimmed", `<a href="https://remote.example/@bob">  @bob</a>`, "")
	check("class names are matched by case", `<a href="https://news.example/a" class="Mention HASHTAG">news</a>`, "https://news.example/a")
	check("a class that only contains the word is not a mention", `<a href="https://news.example/a" class="mentions unhashtag">news</a>`, "https://news.example/a")
	check("a rel value among others is found", `<a href="https://news.example/a" rel="nofollow tag noopener">news</a>`, "")
	check("a rel value that only contains the word is not a tag", `<a href="https://news.example/a" rel="tags">news</a>`, "https://news.example/a")
	check("a link to the post's own URI is skipped", `<a href="https://remote.example/users/alice/statuses/1">me</a>`, "")
	check("a link that differs from the post by a slash is kept", `<a href="https://remote.example/@alice/1/">me</a>`, "https://remote.example/@alice/1/")
	check("an upper case scheme is kept as written", `<a href="HTTPS://news.example/a">a</a>`, "HTTPS://news.example/a")
	check("an http link is kept", `<a href="http://news.example/a">a</a>`, "http://news.example/a")
	check("an ftp link is skipped", `<a href="ftp://news.example/a">a</a>`, "")
	check("a protocol-relative link is skipped", `<a href="//news.example/a">a</a>`, "")
	check("an encoded entity in the address is decoded", `<a href="https://news.example/a?x=1&amp;y=2">a</a>`, "https://news.example/a?x=1&y=2")
	check("a comment that looks like an anchor is skipped", `<!-- <a href="https://one.example/">x</a> --><a href="https://two.example/">y</a>`, "https://two.example/")
	check("plain text with no markup yields nothing", `https://news.example/a`, "")
	check("invalid UTF-8 around an anchor is tolerated", "\xff<a href=\"https://news.example/a\">\xfe</a>", "https://news.example/a")
	check("a link over the size limit is skipped", `<a href="https://news.example/`+strings.Repeat("a", 2000)+`">long</a>`, "")
}

// TestFirstCardLink_PostWithNoAddresses confirms an empty link never matches a post that has no URL or URI
func TestFirstCardLink_PostWithNoAddresses(t *testing.T) {

	status := &object.Status{Content: `<a href="">x</a><a href="https://news.example/a">a</a>`}
	require.Equal(t, "https://news.example/a", firstCardLink(status))
}

// TestIsCardLink covers each reason an anchor can or cannot become a card
func TestIsCardLink(t *testing.T) {

	status := m2CardStatus("")

	check := func(name string, href string, skip bool, text string, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, isCardLink(status, href, skip, text))
		})
	}

	check("a web link with ordinary text is a card", "https://news.example/a", false, "news", true)
	check("a web link with no text is a card", "https://news.example/a", false, "", true)
	check("a link marked to skip is not a card", "https://news.example/a", true, "news", false)
	check("an empty address is not a card", "", false, "news", false)
	check("a relative address is not a card", "/about", false, "news", false)
	check("a mailto address is not a card", "mailto:a@news.example", false, "news", false)
	check("an address that does not parse is not a card", "https://news.example/%zz", false, "news", false)
	check("text starting with an at sign is not a card", "https://news.example/a", false, "@bob", false)
	check("text starting with a hashtag sign is not a card", "https://news.example/a", false, "#go", false)
	check("text starting with spaces then an at sign is not a card", "https://news.example/a", false, " \n\t@bob", false)
	check("an at sign later in the text is fine", "https://news.example/a", false, "mail me@news", true)
	check("a full-width hashtag sign is not a hashtag sign", "https://news.example/a", false, "＃go", true)
	check("the post's own URL is not a card", "https://remote.example/@alice/1", false, "permalink", false)
	check("the post's own URI is not a card", "https://remote.example/users/alice/statuses/1", false, "permalink", false)
	check("the post's URL in another case is a card", "https://REMOTE.example/@alice/1", false, "permalink", true)
}

// TestApplyLinkCard_LeavesPostsThatNeedNoLookup confirms a post with a card, media, or no link is not looked up
func TestApplyLinkCard_LeavesPostsThatNeedNoLookup(t *testing.T) {

	// A nil factory and session panic if they are used, so passing them proves nothing is looked up
	check := func(name string, status object.Status) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			before := status.Card
			require.NotPanics(t, func() { applyLinkCard(nil, nil, &status) })
			require.Same(t, before, status.Card)
		})
	}

	link := `<a href="https://news.example/a">a</a>`

	check("a post that has a card keeps it", object.Status{Content: link, Card: &object.PreviewCard{URL: "https://kept.example"}})
	check("a post that shows media gets no card", object.Status{Content: link, MediaAttachments: []object.MediaAttachment{{ID: "1"}}})
	check("a post with no text gets no card", object.Status{})
	check("a post with no usable link gets no card", object.Status{Content: `<a href="/about">about</a>`})
}

// FuzzFirstCardLink confirms any HTML yields either nothing or a web link that is not the post itself
func FuzzFirstCardLink(f *testing.F) {

	for _, seed := range []string{
		``,
		`<p>Read <a href="https://news.example/story">this</a></p>`,
		`<a href="https://remote.example/@bob" class="u-url mention">@<span>bob</span></a>`,
		`<a href="https://news.example/a">never closed`,
		`<a href="https://one.example/">one <a href="https://two.example/">two</a></a>`,
		"\xff<a href=\"https://news.example/a\">\xfe</a>",
		`<a href=https://remote.example/@alice/1>me</a>`,
		`</a></a><a href="javascript:alert(1)">x</a>`,
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, content string) {

		status := m2CardStatus(content)
		link := firstCardLink(status)

		if link == "" {
			return
		}

		lowered := strings.ToLower(link)
		require.True(t, strings.HasPrefix(lowered, "http://") || strings.HasPrefix(lowered, "https://"), "link %q", link)
		require.NotEqual(t, status.URL, link)
		require.NotEqual(t, status.URI, link)
		require.Equal(t, strings.TrimSpace(link), link)
		require.LessOrEqual(t, len(link), 2000)
	})
}

// TestApplyLinkCard_Live reads and queues link previews against a real common database
func TestApplyLinkCard_Live(t *testing.T) {

	live := m2NewLive(t)
	session := live.m2Session(t)
	previews := live.factory.LinkPreview()

	// queued counts the "read this page" tasks waiting for a link
	queued := func(link string) int64 {
		count, err := live.server.CommonDatabase().Collection("Queue").CountDocuments(context.Background(), bson.M{"signature": service.TaskFetchLinkPreview + ":" + link})
		require.NoError(t, err)
		return count
	}

	t.Run("a cached page becomes the post's card", func(t *testing.T) {

		link := "https://news.example/ready"
		require.NoError(t, previews.Save(context.Background(), model.LinkPreview{
			URL: link, Status: model.LinkPreviewStatusReady, Title: "A story", Description: "About things", ProviderName: "News",
			ExpiresAt: time.Now().Add(time.Hour),
		}))

		status := m2CardStatus(`<p><a href="` + link + `">read</a></p>`)
		applyLinkCard(live.factory, session, status)

		require.NotNil(t, status.Card)
		require.Equal(t, link, status.Card.URL)
		require.Equal(t, "A story", status.Card.Title)
		require.Equal(t, "About things", status.Card.Description)
		require.Equal(t, "News", status.Card.ProviderName)
		require.Equal(t, "link", status.Card.Type)
		require.Zero(t, queued(link), "a cached page is not read again")
	})

	t.Run("a page cached as unreadable leaves the post with no card and is not queued again", func(t *testing.T) {

		link := "https://news.example/failed"
		require.NoError(t, previews.Save(context.Background(), model.LinkPreview{URL: link, Status: model.LinkPreviewStatusFailed, ExpiresAt: time.Now().Add(time.Hour)}))

		status := m2CardStatus(`<a href="` + link + `">read</a>`)
		applyLinkCard(live.factory, session, status)

		require.Nil(t, status.Card)
		require.Zero(t, queued(link))
	})

	t.Run("a page that is not cached is queued once, however often it is asked for", func(t *testing.T) {

		link := "https://news.example/unread"

		for range 3 {
			status := m2CardStatus(`<a href="` + link + `">read</a>`)
			applyLinkCard(live.factory, session, status)
			require.Nil(t, status.Card, "no card this time")
		}

		require.Equal(t, int64(1), queued(link))
	})

	t.Run("an expired page counts as not cached", func(t *testing.T) {

		link := "https://news.example/expired"
		require.NoError(t, previews.Save(context.Background(), model.LinkPreview{URL: link, Status: model.LinkPreviewStatusReady, Title: "Old", ExpiresAt: time.Now().Add(-time.Minute)}))

		status := m2CardStatus(`<a href="` + link + `">read</a>`)
		applyLinkCard(live.factory, session, status)

		require.Nil(t, status.Card)
		require.Equal(t, int64(1), queued(link))
	})

	t.Run("only the first usable link is looked up", func(t *testing.T) {

		first := "https://news.example/first"
		second := "https://news.example/second"
		require.NoError(t, previews.Save(context.Background(), model.LinkPreview{URL: second, Status: model.LinkPreviewStatusReady, Title: "Second", ExpiresAt: time.Now().Add(time.Hour)}))

		status := m2CardStatus(`<a href="https://remote.example/@bob" class="mention">@bob</a> <a href="` + first + `">one</a> <a href="` + second + `">two</a>`)
		applyLinkCard(live.factory, session, status)

		require.Nil(t, status.Card)
		require.Equal(t, int64(1), queued(first))
		require.Zero(t, queued(second))
	})

	t.Run("a database failure leaves the post with no card and queues nothing", func(t *testing.T) {

		link := "https://news.example/cancelled"

		// A session whose context is already cancelled makes the cache read fail with something other than "not found"
		cancelled, cancel, err := live.factory.Session(time.Minute)
		require.NoError(t, err)
		cancel()

		status := m2CardStatus(`<a href="` + link + `">read</a>`)
		applyLinkCard(live.factory, cancelled, status)

		require.Nil(t, status.Card)
		require.Zero(t, queued(link))
	})
}
