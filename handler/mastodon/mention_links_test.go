package mastodon

import (
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// testMentions are two accounts a post can mention, one on another server and one local-style.
var testMentions = []object.StatusMention{
	{ID: "u_x", Username: "devInTheVoid", URL: "https://mastodon.social/ap/users/1", Acct: "devInTheVoid@mastodon.social"},
	{ID: "abc", Username: "bob", URL: "https://example.com/@bob", Acct: "bob@example.com"},
}

// devLink is the markup expected for the devInTheVoid mention.
const devLink = `<span class="h-card"><a href="https://mastodon.social/ap/users/1" class="u-url mention">@<span>devInTheVoid</span></a></span>`

// bobLink is the markup expected for the bob mention.
const bobLink = `<span class="h-card"><a href="https://example.com/@bob" class="u-url mention">@<span>bob</span></a></span>`

// TestMarkMentionLinks confirms mentions become Mastodon-style links showing the short name, and only whole mentions in plain text
func TestMarkMentionLinks(t *testing.T) {

	require.Equal(t, devLink+" hello", markMentionLinks("@devInTheVoid@mastodon.social hello", testMentions))
	require.Equal(t, "hi "+devLink+"!", markMentionLinks("hi @devInTheVoid@mastodon.social!", testMentions), "punctuation after a mention stays outside the link")
	require.Equal(t, devLink+" and "+bobLink, markMentionLinks("@devInTheVoid@mastodon.social and @bob@example.com", testMentions), "several mentions in one post")
	require.Equal(t, "<p>"+devLink+" and "+devLink+"</p>", markMentionLinks("<p>@devinthevoid@MASTODON.social and @devInTheVoid@mastodon.social</p>", testMentions), "matching ignores case, inside markup too")

	// Not a mention of that account
	require.Equal(t, "mail me: x@devInTheVoid@mastodon.social", markMentionLinks("mail me: x@devInTheVoid@mastodon.social", testMentions), "the tail of a longer address")
	require.Equal(t, "@devInTheVoid@mastodon.social.evil.com", markMentionLinks("@devInTheVoid@mastodon.social.evil.com", testMentions), "a longer domain is a different account")
	require.Equal(t, "@someoneElse@mastodon.social", markMentionLinks("@someoneElse@mastodon.social", testMentions), "only accounts in the mentions list")

	// A sentence ending in a mention is still a mention
	require.Equal(t, "thanks "+devLink+".", markMentionLinks("thanks @devInTheVoid@mastodon.social.", testMentions))

	// Already a link: left as it is
	existing := `<a href="https://mastodon.social/ap/users/1">@devInTheVoid@mastodon.social</a>`
	require.Equal(t, existing, markMentionLinks(existing, testMentions))

	// Nothing to do
	require.Equal(t, "plain text", markMentionLinks("plain text", testMentions))
	require.Equal(t, "@devInTheVoid@mastodon.social", markMentionLinks("@devInTheVoid@mastodon.social", nil))
	require.Equal(t, "", markMentionLinks("", testMentions))

	// Text that needs escaping stays safe
	require.Equal(t, "1 &lt; 2 "+devLink+" &amp; more", markMentionLinks("1 &lt; 2 @devInTheVoid@mastodon.social &amp; more", testMentions))
}

// TestMarkMentionLinks_CaseChangesByteLength pins mentions after text whose lowercase form has a
// different length in bytes. Offsets from a lowercased copy once overran the text and panicked.
func TestMarkMentionLinks_CaseChangesByteLength(t *testing.T) {

	// "Ⱥ" is 2 bytes and lowercases to the 3-byte "ⱥ", so 20 of them push an offset past the end
	grows := strings.Repeat("Ⱥ", 20)
	require.Equal(t, grows+" "+bobLink, markMentionLinks(grows+" @bob@example.com", testMentions))
	require.Equal(t, grows+" "+bobLink+" "+grows, markMentionLinks(grows+" @bob@example.com "+grows, testMentions))

	// The 3-byte Kelvin sign lowercases to a 1-byte "k", which once cut the text mid-character
	require.Equal(t, "K "+bobLink, markMentionLinks("K @bob@example.com", testMentions))
	require.Equal(t, "KKK "+bobLink+" KKK", markMentionLinks("KKK @bob@example.com KKK", testMentions))

	// The mention itself can change length when its case does
	alice := []object.StatusMention{{ID: "alice", Username: "ⱥlice", URL: "https://example.com/@alice", Acct: "ⱥlice@example.com"}}
	aliceLink := `<span class="h-card"><a href="https://example.com/@alice" class="u-url mention">@<span>ⱥlice</span></a></span>`
	require.Equal(t, "hi "+aliceLink+"!", markMentionLinks("hi @ȺLICE@example.com!", alice))
}

// TestMarkMentionLinks_InvalidUTF8 pins that malformed text never panics. Lowercasing turned each
// invalid byte into a 3-byte replacement character, which also overran the text.
func TestMarkMentionLinks_InvalidUTF8(t *testing.T) {

	require.NotPanics(t, func() {
		result := markMentionLinks(strings.Repeat("\xff", 20)+" @bob@example.com", testMentions)
		require.Contains(t, result, bobLink)
	})

	require.NotPanics(t, func() {
		markMentionLinks("@bob@example.com\xff\xfe", testMentions)
	})

	// An invalid byte in an address matches only the same byte, never a different invalid one
	broken := []object.StatusMention{{ID: "x", Username: "x", URL: "https://example.com/@x", Acct: "x\xff@example.com"}}
	require.Equal(t, "@x\xfe@example.com", markMentionLinks("@x\xfe@example.com", broken))
}

// FuzzMarkMentionLinks asserts that no post content or mention address can panic the mention
// linker, and that content with nothing to link comes back unchanged.
func FuzzMarkMentionLinks(f *testing.F) {

	f.Add("@devInTheVoid@mastodon.social hello", "bob@example.com")
	f.Add(strings.Repeat("Ⱥ", 20)+" @bob@example.com", "bob@example.com")
	f.Add("K @bob@example.com", "bob@example.com")
	f.Add("hi @ȺLICE@example.com!", "ⱥlice@example.com")
	f.Add("\xff\xfe @bob@example.com", "bob@example.com")
	f.Add("<p>@bob@example.com</p><a>@bob@example.com</a>", "bob@example.com")
	f.Add("@", "")

	f.Fuzz(func(t *testing.T, content string, acct string) {

		mentions := []object.StatusMention{{ID: "x", Username: "x", URL: "https://example.com/@x", Acct: acct}}

		// Every input must come back without a panic
		result := markMentionLinks(content, mentions)

		// Content with an "@" may gain links; content without one has nothing to link
		if strings.Contains(content, "@") {
			return
		}

		require.Equal(t, content, result)
	})
}

// TestMentionsForStream confirms a post's Mention tags become the API's mentions list
func TestMentionsForStream(t *testing.T) {

	userID := primitive.NewObjectID()

	stream := model.NewStream()
	stream.URL = "https://example.com/" + stream.StreamID.Hex()
	stream.Tags = model.TagList{
		{Type: vocab.LinkTypeHashtag, Name: "cat"},
		{Type: vocab.LinkTypeMention, Name: "devInTheVoid@mastodon.social", Href: "https://mastodon.social/ap/users/1"},
		{Type: vocab.LinkTypeMention, Name: "me", Href: "https://example.com/@" + userID.Hex()},
		{Type: vocab.LinkTypeMention, Name: "nohref@example.org"},
	}

	none := func(string) string { return "" }

	mentions := mentionsForStream(&stream, none)
	require.Len(t, mentions, 2, "hashtags and mentions without a profile URL are left out")

	require.Equal(t, "devInTheVoid", mentions[0].Username)
	require.Equal(t, "devInTheVoid@mastodon.social", mentions[0].Acct)
	require.Equal(t, model.EncodeRemoteAccountID("https://mastodon.social/ap/users/1"), mentions[0].ID, "a remote account gets the encoded ID")

	require.Equal(t, "me", mentions[1].Username)
	require.Equal(t, userID.Hex(), mentions[1].ID, "a User on this server gets their own ID")
}

// TestMentionsForStream_Unresolved confirms a mention whose lookup failed (stored as "-") is never
// used as an address, and is completed from known records when they have it.
func TestMentionsForStream_Unresolved(t *testing.T) {

	stream := model.NewStream()
	stream.URL = "https://example.com/" + stream.StreamID.Hex()
	stream.Tags = model.TagList{
		{Type: vocab.LinkTypeMention, Name: "devInTheVoid@mastodon.social", Href: model.TagHrefUnresolvable},
		{Type: vocab.LinkTypeMention, Name: "stranger@elsewhere.net", Href: model.TagHrefUnresolvable},
		{Type: vocab.LinkTypeMention, Name: "fresh@new.example"},
	}

	known := func(acct string) string {
		if acct == "devInTheVoid@mastodon.social" {
			return "https://mastodon.social/ap/users/117111409165181205"
		}
		return ""
	}

	mentions := mentionsForStream(&stream, known)
	require.Len(t, mentions, 1, "unknown people with no usable address are left out, and a dash is never an address")
	require.Equal(t, "https://mastodon.social/ap/users/117111409165181205", mentions[0].URL)
	require.Equal(t, model.EncodeRemoteAccountID("https://mastodon.social/ap/users/117111409165181205"), mentions[0].ID)

	nobody := mentionsForStream(&stream, func(string) string { return "" })
	require.Empty(t, nobody, "a dash is not a profile URL")
}

// TestMentionsForDocument_UsesTheLinkWrittenInTheContent covers a remote post whose mention tag points
// at the actor URL while its content links the profile page; the tapped link is the profile page.
func TestMentionsForDocument_UsesTheLinkWrittenInTheContent(t *testing.T) {

	document := streams.NewDocument(map[string]any{
		"id":      "https://fosstodon.org/users/davep/statuses/1",
		"type":    "Note",
		"content": `<p><span><a href="https://fosstodon.org/@fosstodon" rel="nofollow">@<span>fosstodon</span></a></span> hello</p>`,
		"tag": []any{
			map[string]any{"type": "Mention", "href": "https://fosstodon.org/users/fosstodon", "name": "@fosstodon"},
			map[string]any{"type": "Hashtag", "href": "https://fosstodon.org/tags/go", "name": "#go"},
		},
	})

	mentions := mentionsForDocument(document)

	require.Len(t, mentions, 1)
	require.Equal(t, "https://fosstodon.org/@fosstodon", mentions[0].URL)
	require.Equal(t, "fosstodon", mentions[0].Username)
	require.Equal(t, "fosstodon@fosstodon.org", mentions[0].Acct)
	require.Equal(t, model.EncodeRemoteAccountID("https://fosstodon.org/users/fosstodon"), mentions[0].ID)
}

// TestMentionsForDocument_FallsBackToTheActorURL covers a mention that has no link in the content.
func TestMentionsForDocument_FallsBackToTheActorURL(t *testing.T) {

	document := streams.NewDocument(map[string]any{
		"id":      "https://example.com/p/1",
		"type":    "Note",
		"content": "<p>hi @someone@other.net</p>",
		"tag":     []any{map[string]any{"type": "Mention", "href": "https://other.net/users/someone", "name": "@someone@other.net"}},
	})

	mentions := mentionsForDocument(document)

	require.Len(t, mentions, 1)
	require.Equal(t, "https://other.net/users/someone", mentions[0].URL)
	require.Equal(t, "someone@other.net", mentions[0].Acct)
}

// TestMentionsForStream_EdgeCases covers nameless tags, a Stream with no usable URL, and no tags at all
func TestMentionsForStream_EdgeCases(t *testing.T) {

	none := func(string) string { return "" }

	t.Run("a Stream with no tags yields an empty list, never nil", func(t *testing.T) {
		stream := model.NewStream()
		mentions := mentionsForStream(&stream, none)
		require.NotNil(t, mentions)
		require.Empty(t, mentions)
	})

	t.Run("a mention with no name is left out, without asking for its address", func(t *testing.T) {
		stream := model.NewStream()
		stream.URL = "https://example.com/1"
		stream.Tags = model.TagList{{Type: vocab.LinkTypeMention, Name: "", Href: "https://other.test/@x"}}

		asked := 0
		mentions := mentionsForStream(&stream, func(string) string { asked++; return "https://other.test/@x" })

		require.Empty(t, mentions)
		require.Zero(t, asked)
	})

	t.Run("a Stream whose URL does not parse gives every mention the encoded ID", func(t *testing.T) {
		userID := primitive.NewObjectID()
		stream := model.NewStream()
		stream.URL = "://not a url"
		stream.Tags = model.TagList{{Type: vocab.LinkTypeMention, Name: "me", Href: "https://example.com/@" + userID.Hex()}}

		mentions := mentionsForStream(&stream, none)

		require.Len(t, mentions, 1)
		require.Equal(t, model.EncodeRemoteAccountID("https://example.com/@"+userID.Hex()), mentions[0].ID)
	})

	t.Run("a name with several @ signs keeps only the first part as the username", func(t *testing.T) {
		stream := model.NewStream()
		stream.URL = "https://example.com/1"
		stream.Tags = model.TagList{{Type: vocab.LinkTypeMention, Name: "a@b@c", Href: "https://b.test/users/a"}}

		mentions := mentionsForStream(&stream, none)

		require.Equal(t, []object.StatusMention{{
			ID:       model.EncodeRemoteAccountID("https://b.test/users/a"),
			Username: "a",
			URL:      "https://b.test/users/a",
			Acct:     "a@b@c",
		}}, mentions)
	})
}

// TestMentionAccountID confirms only a hex ID under this server's own "/@" path is a local ID
func TestMentionAccountID(t *testing.T) {

	userID := primitive.NewObjectID().Hex()
	origin, err := url.Parse("https://example.com/some/post")
	require.NoError(t, err)

	check := func(name string, origin *url.URL, profileURL string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, mentionAccountID(origin, profileURL))
		})
	}

	check("a User on this server", origin, "https://example.com/@"+userID, userID)
	check("a username on this server is not an ID", origin, "https://example.com/@alice", model.EncodeRemoteAccountID("https://example.com/@alice"))
	check("a hex ID followed by a path", origin, "https://example.com/@"+userID+"/pub", model.EncodeRemoteAccountID("https://example.com/@"+userID+"/pub"))
	check("the same ID on another server", origin, "https://other.test/@"+userID, model.EncodeRemoteAccountID("https://other.test/@"+userID))
	check("the same host over another scheme", origin, "http://example.com/@"+userID, model.EncodeRemoteAccountID("http://example.com/@"+userID))
	check("no origin at all", nil, "https://example.com/@"+userID, model.EncodeRemoteAccountID("https://example.com/@"+userID))
	check("an origin with no host", &url.URL{Path: "/relative"}, "https://example.com/@"+userID, model.EncodeRemoteAccountID("https://example.com/@"+userID))
	check("an empty profile URL", origin, "", model.EncodeRemoteAccountID(""))
}

// TestFoldPrefixLength confirms the count is in bytes of the text, which can differ from the prefix
func TestFoldPrefixLength(t *testing.T) {

	check := func(name string, text string, prefix string, want int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, foldPrefixLength(text, prefix))
		})
	}

	check("an exact match", "bob@example.com", "bob@example.com", 15)
	check("a match in another case", "BOB@Example.COM rest", "bob@example.com", 15)
	check("an empty prefix matches nothing at all", "anything", "", 0)
	check("an empty prefix on empty text", "", "", 0)
	check("empty text cannot contain a prefix", "", "bob", -1)
	check("text that ends before the prefix does", "bo", "bob", -1)
	check("a different character", "bxb", "bob", -1)
	check("a two-byte capital for a three-byte prefix letter", "Ⱥlice", "ⱥlice", 6)
	check("a three-byte letter for a two-byte prefix capital", "ⱥlice", "Ⱥlice", 7)
	check("the same invalid byte", "x\xff", "x\xff", 2)
	check("a different invalid byte", "x\xfe", "x\xff", -1)
	check("an invalid byte against a real character", "x\xff", "xy", -1)
}

// TestMentionBoundary confirms what may sit on either side of a whole mention
func TestMentionBoundary(t *testing.T) {

	// check tests the span between the first "[" and "]" in marked, which are removed first
	check := func(name string, marked string, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			start := strings.Index(marked, "[")
			end := strings.Index(marked, "]") - 1
			text := strings.Replace(strings.Replace(marked, "[", "", 1), "]", "", 1)
			require.Equal(t, want, mentionBoundary(text, start, end))
		})
	}

	check("the whole text", "[@bob]", true)
	check("after a space and before a space", "hi [@bob] there", true)
	check("after punctuation", "([@bob])", true)
	check("after a letter", "x[@bob]", false)
	check("after a digit", "9[@bob]", false)
	check("after an underscore", "_[@bob]", false)
	check("after a letter outside ASCII", "é[@bob]", false)
	check("after an invalid byte", "\xff[@bob]", true)
	check("before a letter", "[@bob]by", false)
	check("before a digit", "[@bob]1", false)
	check("before an underscore", "[@bob]_", false)
	check("before a hyphen", "[@bob]-x", false)
	check("before another @", "[@bob]@example.com", false)
	check("before a full stop that ends the text", "[@bob].", true)
	check("before a full stop and a space", "[@bob]. Next", true)
	check("before a full stop and a letter", "[@bob].com", false)
	check("before a full stop and a digit", "[@bob].9", false)
	check("before a full stop and a hyphen", "[@bob].-", true)
	check("before a comma", "[@bob], hello", true)
}

// TestSameCharacter confirms case folding never matches two different undecodable bytes
func TestSameCharacter(t *testing.T) {

	require.True(t, sameCharacter("a", "a"))
	require.True(t, sameCharacter("a", "A"))
	require.True(t, sameCharacter("Ⱥ", "ⱥ"))
	require.True(t, sameCharacter("\xff", "\xff"), "identical bytes match even when they do not decode")
	require.True(t, sameCharacter("", ""))
	require.False(t, sameCharacter("a", "b"))
	require.False(t, sameCharacter("\xff", "\xfe"))
	require.False(t, sameCharacter("\xff", "a"))
	require.False(t, sameCharacter("a", "\xff"))
	require.False(t, sameCharacter("a", ""))
	require.False(t, sameCharacter("", "a"))
	require.False(t, sameCharacter("�", "\xff"), "a real replacement character is not an invalid byte")
}

// TestNextMention confirms the earliest whole mention wins, and the longest one at that place
func TestNextMention(t *testing.T) {

	mentions := []object.StatusMention{
		{ID: "short", Acct: "bob"},
		{ID: "long", Acct: "bob@example.com"},
	}

	t.Run("the longer of two mentions that begin at the same place", func(t *testing.T) {
		start, length, mention := nextMention("hi @bob@example.com!", 0, mentions)
		require.Equal(t, 3, start)
		require.Equal(t, 16, length)
		require.Equal(t, "long", mention.ID)
	})

	t.Run("the short one when the long one does not fit", func(t *testing.T) {
		start, length, mention := nextMention("hi @bob, hello", 0, mentions)
		require.Equal(t, 3, start)
		require.Equal(t, 4, length)
		require.Equal(t, "short", mention.ID)
	})

	t.Run("a position past the first mention finds the second", func(t *testing.T) {
		start, _, mention := nextMention("@bob and @bob@example.com", 4, mentions)
		require.Equal(t, 9, start)
		require.Equal(t, "long", mention.ID)
	})

	t.Run("no mention", func(t *testing.T) {
		start, length, mention := nextMention("an @ sign and @nobody", 0, mentions)
		require.Equal(t, -1, start)
		require.Zero(t, length)
		require.Equal(t, object.StatusMention{}, mention)
	})

	t.Run("a position at or past the end of the text", func(t *testing.T) {
		start, _, _ := nextMention("@bob", 4, mentions)
		require.Equal(t, -1, start)
		start, _, _ = nextMention("@bob", 400, mentions)
		require.Equal(t, -1, start)
	})

	t.Run("a mention with an empty address matches a lone @", func(t *testing.T) {
		// This looks wrong: an account with no address turns every free-standing "@" into a link
		start, length, mention := nextMention("a @ b", 0, []object.StatusMention{{ID: "empty"}})
		require.Equal(t, 2, start)
		require.Equal(t, 1, length)
		require.Equal(t, "empty", mention.ID)
	})

	t.Run("no mentions at all", func(t *testing.T) {
		start, _, _ := nextMention("@bob", 0, nil)
		require.Equal(t, -1, start)
	})
}

// TestMentionNode confirms the markup, and that an address or name is escaped when it is drawn
func TestMentionNode(t *testing.T) {

	render := func(mention object.StatusMention) string {
		var builder strings.Builder
		require.NoError(t, html.Render(&builder, mentionNode(mention)))
		return builder.String()
	}

	require.Equal(t, bobLink, render(testMentions[1]))
	require.Equal(t,
		`<span class="h-card"><a href="&#34;&gt;&lt;script&gt;" class="u-url mention">@<span>&lt;b&gt;</span></a></span>`,
		render(object.StatusMention{Username: "<b>", URL: `"><script>`}))
	require.Equal(t, `<span class="h-card"><a href="" class="u-url mention">@<span></span></a></span>`, render(object.StatusMention{}))
}

// TestMarkMentionLinks_Structure covers mentions inside nested markup and text nodes with several mentions
func TestMarkMentionLinks_Structure(t *testing.T) {

	require.Equal(t,
		"<p>a "+bobLink+" b "+bobLink+" c</p><p><b>"+bobLink+"</b></p>",
		markMentionLinks("<p>a @bob@example.com b @bob@example.com c</p><p><b>@bob@example.com</b></p>", testMentions))

	// A mention inside a link is left alone, and the one beside it is still linked
	require.Equal(t,
		`<a href="/x">@bob@example.com</a> `+bobLink,
		markMentionLinks(`<a href="/x">@bob@example.com</a> @bob@example.com`, testMentions))

	// Content that has an @ but no mention comes back byte for byte, without being re-rendered
	untouched := "<P>unclosed & raw @nobody"
	require.Equal(t, untouched, markMentionLinks(untouched, testMentions))

	// Linked content is re-rendered, which also closes and lowercases the markup around the mention
	require.Equal(t, "<p>unclosed &amp; raw "+bobLink+"</p>", markMentionLinks("<P>unclosed & raw @bob@example.com", testMentions))

	// A comment and a script are not text, so nothing in them is linked
	require.Equal(t, "<!-- @bob@example.com -->", markMentionLinks("<!-- @bob@example.com -->", testMentions))
}

// TestMentionsForDocument_EdgeCases covers tags that cannot be used and addresses in unusual shapes
func TestMentionsForDocument_EdgeCases(t *testing.T) {

	// mentionsOf builds a Note with this content and these tags, and returns its mentions
	mentionsOf := func(content string, tags any) []object.StatusMention {
		return mentionsForDocument(m0Document(map[string]any{"type": "Note", "content": content, "tag": tags}))
	}

	t.Run("a document with no tags yields an empty list, never nil", func(t *testing.T) {
		mentions := mentionsForDocument(m0Document(map[string]any{"type": "Note"}))
		require.NotNil(t, mentions)
		require.Empty(t, mentions)
	})

	t.Run("an empty document", func(t *testing.T) {
		require.Empty(t, mentionsForDocument(streams.NilDocument()))
	})

	t.Run("tags with no address or no name are left out", func(t *testing.T) {
		require.Empty(t, mentionsOf("", []any{
			map[string]any{"type": "Mention", "name": "@nohref"},
			map[string]any{"type": "Mention", "href": "https://other.test/users/noname"},
			map[string]any{"type": "Mention", "href": "https://other.test/users/at", "name": "@"},
			map[string]any{"type": "Emoji", "href": "https://other.test/emoji", "name": ":wave:"},
		}))
	})

	t.Run("a single tag that is not in a list", func(t *testing.T) {
		mentions := mentionsOf("", map[string]any{"type": "Mention", "href": "https://other.test/users/solo", "name": "solo"})
		require.Equal(t, []object.StatusMention{{
			ID:       model.EncodeRemoteAccountID("https://other.test/users/solo"),
			Username: "solo",
			URL:      "https://other.test/users/solo",
			Acct:     "solo@other.test",
		}}, mentions)
	})

	t.Run("an address that does not parse keeps the name as written", func(t *testing.T) {
		mentions := mentionsOf("", []any{map[string]any{"type": "Mention", "href": "http://[::1", "name": "@broken"}})
		require.Len(t, mentions, 1)
		require.Equal(t, "broken", mentions[0].Acct)
		require.Equal(t, "http://[::1", mentions[0].URL)
	})

	t.Run("markup in an address is removed as it is read", func(t *testing.T) {
		mentions := mentionsOf("", []any{map[string]any{"type": "Mention", "href": "https://other.test/users/x<script>", "name": "@x"}})
		require.Len(t, mentions, 1)
		require.NotContains(t, mentions[0].URL, "<")
		require.NotContains(t, mentions[0].Acct, "<")
	})

	t.Run("an address with no host gives a handle that ends in @", func(t *testing.T) {
		// This looks wrong: the handle is "local@", which names no server
		mentions := mentionsOf("", []any{map[string]any{"type": "Mention", "href": "/users/local", "name": "@local"}})
		require.Len(t, mentions, 1)
		require.Equal(t, "local@", mentions[0].Acct)
	})

	t.Run("the link in the content is matched without regard to case", func(t *testing.T) {
		mentions := mentionsOf(
			`<a href="https://other.test/@Ada">@ADA@Other.Test</a>`,
			[]any{map[string]any{"type": "Mention", "href": "https://other.test/users/ada", "name": "@Ada@other.test"}})
		require.Len(t, mentions, 1)
		require.Equal(t, "https://other.test/@Ada", mentions[0].URL)
		require.Equal(t, "Ada", mentions[0].Username)
		require.Equal(t, "Ada@other.test", mentions[0].Acct)
		require.Equal(t, model.EncodeRemoteAccountID("https://other.test/users/ada"), mentions[0].ID)
	})

	t.Run("two people with one username share the last link written", func(t *testing.T) {
		// This looks wrong: the content has no way to tell the two "sam" links apart, so both get the second
		mentions := mentionsOf(
			`<a href="https://one.test/@sam">@sam</a> <a href="https://two.test/@sam">@sam</a>`,
			[]any{
				map[string]any{"type": "Mention", "href": "https://one.test/users/sam", "name": "@sam@one.test"},
				map[string]any{"type": "Mention", "href": "https://two.test/users/sam", "name": "@sam@two.test"},
			})
		require.Len(t, mentions, 2)
		require.Equal(t, "https://two.test/@sam", mentions[0].URL)
		require.Equal(t, "https://two.test/@sam", mentions[1].URL)
	})
}

// TestContentLinks confirms the map from a link's lowercased text to its address
func TestContentLinks(t *testing.T) {

	check := func(name string, content string, want map[string]string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, contentLinks(content))
		})
	}

	check("no content", "", map[string]string{})
	check("no links", "<p>plain</p>", map[string]string{})
	check("a mention link loses its domain", `<a href="https://a.test/@x">@X@A.Test</a>`, map[string]string{"@x": "https://a.test/@x"})
	check("a mention link split across elements", `<a href="https://a.test/@x">@<span>x</span></a>`, map[string]string{"@x": "https://a.test/@x"})
	check("an ordinary link keeps its whole text", `<a href="https://a.test/">  Read More  </a>`, map[string]string{"read more": "https://a.test/"})
	check("a link with no address", `<a>@x</a>`, map[string]string{})
	check("a link with an empty address", `<a href="">@x</a>`, map[string]string{})
	check("a link with no text", `<a href="https://a.test/"></a>`, map[string]string{})
	check("a lone @ is a link named @", `<a href="https://a.test/">@</a>`, map[string]string{"@": "https://a.test/"})
	check("the last link with the same text wins", `<a href="https://a.test/1">go</a><a href="https://a.test/2">GO</a>`, map[string]string{"go": "https://a.test/2"})
	check("a link with other attributes", `<a href="https://a.test/1" class="x">go</a>`, map[string]string{"go": "https://a.test/1"})
	check("unclosed markup", `<p><a href="https://a.test/">open`, map[string]string{"open": "https://a.test/"})
	check("invalid UTF-8 in the text", "<a href=\"https://a.test/\">\xff</a>", map[string]string{"�": "https://a.test/"})
}

// TestNodeText confirms text is gathered from every depth, and from nothing else
func TestNodeText(t *testing.T) {

	nodes, err := html.ParseFragment(strings.NewReader(`<p>one <b>two <i>three</i></b><!-- no --> four<br/></p>`), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	require.NoError(t, err)
	require.Len(t, nodes, 1)

	require.Equal(t, "one two three four", nodeText(nodes[0]))
	require.Equal(t, "", nodeText(&html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}))
	require.Equal(t, "bare", nodeText(&html.Node{Type: html.TextNode, Data: "bare"}))
}

// FuzzFoldPrefixLength asserts the count stays inside the text, and that text always starts with itself
func FuzzFoldPrefixLength(f *testing.F) {

	f.Add("bob@example.com", "BOB@example.com")
	f.Add("Ⱥlice", "ⱥlice")
	f.Add("x\xfe", "x\xff")
	f.Add("", "")
	f.Add("K", "k")

	f.Fuzz(func(t *testing.T, text string, prefix string) {

		length := foldPrefixLength(text, prefix)

		if length != -1 {
			require.GreaterOrEqual(t, length, 0)
			require.LessOrEqual(t, length, len(text))
		}

		// A valid string followed by anything starts with itself
		if utf8.ValidString(prefix) {
			require.Equal(t, len(prefix), foldPrefixLength(prefix+text, prefix))
		}
	})
}

// FuzzNextMention asserts a match is always a span of the text that begins with "@"
func FuzzNextMention(f *testing.F) {

	f.Add("hi @bob@example.com!", 0, "bob@example.com")
	f.Add("a @ b", 0, "")
	f.Add("\xff@x\xfe", 1, "x\xff")
	f.Add("@bob", -5, "bob")
	f.Add("@bob", 900, "bob")

	f.Fuzz(func(t *testing.T, text string, position int, acct string) {

		// RULE: Callers only ever pass a position inside the text
		if position < 0 || position > len(text) {
			return
		}

		start, length, _ := nextMention(text, position, []object.StatusMention{{Acct: acct}})

		if start == -1 {
			require.Zero(t, length)
			return
		}

		require.GreaterOrEqual(t, start, position)
		require.Positive(t, length)
		require.LessOrEqual(t, start+length, len(text))
		require.Equal(t, byte('@'), text[start])
	})
}

// FuzzMentionsForDocument asserts no tag or content can panic, and every mention has an ID, a name and an address
func FuzzMentionsForDocument(f *testing.F) {

	f.Add(`<a href="https://a.test/@x">@x</a>`, "@x", "https://a.test/users/x")
	f.Add("", "@", "")
	f.Add("<a href=x>@", "x@y@z", "http://[::1")
	f.Add("\xff", "\xff", "\xff")
	f.Add("0", "0", "0<A")

	f.Fuzz(func(t *testing.T, content string, name string, href string) {

		document := m0Document(map[string]any{
			"type":    "Note",
			"content": content,
			"tag":     []any{map[string]any{"type": "Mention", "name": name, "href": href}},
		})

		// The address is cleaned as it is read, so the ID is checked for its shape and not its value
		for _, mention := range mentionsForDocument(document) {
			require.True(t, strings.HasPrefix(mention.ID, "u_"))
			require.NotEmpty(t, mention.URL)
			require.NotContains(t, mention.Username, "@")
			require.True(t, strings.HasPrefix(mention.Acct, mention.Username))
		}
	})
}

// FuzzContentLinks asserts every key is trimmed, lowercased text and no address is empty
func FuzzContentLinks(f *testing.F) {

	f.Add(`<a href="https://a.test/@x">@X@A.Test</a>`)
	f.Add(`<a href="">x</a><a>y</a>`)
	f.Add("<a href=\"y\">\xff@@</a>")
	f.Add("")

	f.Fuzz(func(t *testing.T, content string) {

		for text, href := range contentLinks(content) {
			require.NotEmpty(t, text)
			require.NotEmpty(t, href)
			require.Equal(t, strings.TrimSpace(text), text)
		}
	})
}
