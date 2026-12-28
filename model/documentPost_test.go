package model

import (
	"net/url"
	"testing"
	"time"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestDocumentFacts confirms what filters are told about a post from another server
func TestDocumentFacts(t *testing.T) {

	date := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	facts := DocumentFacts(streams.NewDocument(map[string]any{
		"type":         "Note",
		"attributedTo": "https://remote.example/ann",
		"inReplyTo":    "https://remote.example/notes/1",
		"summary":      "Spoilers",
		"content":      `<p><a href="https://news.example/story">Story</a></p>`,
		"contentMap":   map[string]any{"en": `<p><a href="https://news.example/story">Story</a></p>`},
		"attachment": []any{
			map[string]any{"type": "Document", "mediaType": "video/mp4", "url": "https://remote.example/movie.mp4"},
			map[string]any{"type": "Link", "href": "https://remote.example/page"},
			map[string]any{"type": "Image"},
		},
	}), date)

	require.Equal(t, PostFacts{
		Author:    "https://remote.example/ann",
		Date:      date,
		Language:  "en",
		Media:     []string{"video"},
		Link:      true,
		Reply:     true,
		Sensitive: true,
	}, facts)

	// An article's summary is its teaser, not a warning
	require.False(t, DocumentFacts(streams.NewDocument(map[string]any{"type": "Article", "summary": "Read on"}), date).Sensitive)
	require.True(t, DocumentFacts(streams.NewDocument(map[string]any{"type": "Question"}), date).Poll)
}

// TestAttachmentMediaType confirms the kind of each attached file, and that a link is not one
func TestAttachmentMediaType(t *testing.T) {

	tests := []struct {
		objectType string
		mediaType  string
		expected   string
	}{
		{vocab.ObjectTypeDocument, "image/png", "image"},
		{vocab.ObjectTypeDocument, "video/mp4", "video"},
		{vocab.ObjectTypeImage, "audio/mpeg", "audio"}, // The MIME type wins
		{vocab.ObjectTypeVideo, "", "video"},
		{vocab.ObjectTypeAudio, "", "audio"},
		{vocab.ObjectTypeImage, "", "image"},
		{vocab.ObjectTypeDocument, "", "image"},
		{"Link", "image/png", ""},
		{"", "", ""},
	}

	for _, test := range tests {
		attachment := streams.NewDocument(map[string]any{"type": test.objectType, "mediaType": test.mediaType})
		require.Equal(t, test.expected, AttachmentMediaType(attachment), test.objectType+" "+test.mediaType)
	}
}

// TestDocumentAuthorURL covers attributedTo, the actor fallback, and neither.
func TestDocumentAuthorURL(t *testing.T) {

	byAttribution := streams.NewDocument(map[string]any{"type": "Note", "id": "https://example.com/n/1", "attributedTo": "https://example.com/users/ben", "actor": "https://example.com/users/other"})
	require.Equal(t, "https://example.com/users/ben", DocumentAuthorURL(byAttribution))

	byActor := streams.NewDocument(map[string]any{"type": "Note", "id": "https://example.com/n/2", "actor": "https://example.com/users/amy"})
	require.Equal(t, "https://example.com/users/amy", DocumentAuthorURL(byActor))

	neither := streams.NewDocument(map[string]any{"type": "Note", "id": "https://example.com/n/3"})
	require.Equal(t, "", DocumentAuthorURL(neither))
}

// TestDocumentAuthorURL_OddShapes confirms the author is read from whatever shape the document uses
func TestDocumentAuthorURL_OddShapes(t *testing.T) {

	check := func(name string, value map[string]any, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, DocumentAuthorURL(streams.NewDocument(value)))
		})
	}

	check("an empty document has no author", map[string]any{}, "")
	check("an embedded author is read by its ID", map[string]any{"attributedTo": map[string]any{"id": "https://a.example/users/amy", "type": "Person"}}, "https://a.example/users/amy")
	check("the first of several authors is used", map[string]any{"attributedTo": []any{"https://a.example/users/amy", "https://b.example/users/bo"}}, "https://a.example/users/amy")
	check("an empty attributedTo falls back to the actor", map[string]any{"attributedTo": "", "actor": "https://a.example/users/amy"}, "https://a.example/users/amy")
	check("a number is not an author", map[string]any{"attributedTo": 42}, "")

	require.Empty(t, DocumentAuthorURL(streams.NilDocument()))
}

// TestDocumentLanguage confirms a post's language is read from its contentMap, as Mastodon sends it
func TestDocumentLanguage(t *testing.T) {

	testCases := map[string]struct {
		document map[string]any
		expected string
	}{
		"one language": {
			document: map[string]any{"content": "<p>Hallo</p>", "contentMap": map[string]any{"de": "<p>Hallo</p>"}},
			expected: "de",
		},
		"regional tag": {
			document: map[string]any{"content": "<p>Olá</p>", "contentMap": map[string]any{"pt-BR": "<p>Olá</p>"}},
			expected: "pt",
		},
		"several, matching the content": {
			document: map[string]any{"content": "<p>Bonjour</p>", "contentMap": map[string]any{"en": "<p>Hello</p>", "fr": "<p>Bonjour</p>"}},
			expected: "fr",
		},
		"several, none matching": {
			document: map[string]any{"content": "<p>Hi</p>", "contentMap": map[string]any{"fr": "<p>Bonjour</p>", "de": "<p>Hallo</p>"}},
			expected: "de",
		},
		"undetermined": {
			document: map[string]any{"content": "<p>?</p>", "contentMap": map[string]any{"und": "<p>?</p>"}},
			expected: "",
		},
		"no contentMap": {
			document: map[string]any{"content": "<p>Hi</p>"},
			expected: "",
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, testCase.expected, DocumentLanguage(streams.NewDocument(testCase.document)))
		})
	}
}

// TestHasWebLink confirms that mentions and hashtags are not counted as links
func TestHasWebLink(t *testing.T) {
	require.True(t, HasWebLink(`<p>Read <a href="https://news.example/story">this</a></p>`))
	require.False(t, HasWebLink(`<p>Hi <a href="https://remote.example/ann" class="u-url mention">@ann</a></p>`))
	require.False(t, HasWebLink(`<p><a href="https://localhost/tags/soup" class="mention hashtag" rel="tag">#soup</a></p>`))
	require.False(t, HasWebLink(`<p>No links</p>`))
}

// TestSameHost confirms that only two web addresses on one host match
func TestSameHost(t *testing.T) {
	require.True(t, SameHost("https://remote.example/ann", "https://remote.example/notes/1"))
	require.False(t, SameHost("https://remote.example/ann", "https://evil.example/notes/1"))
	require.False(t, SameHost("https://remote.example/ann", "https://remote.example.evil.example/notes/1"))
	require.False(t, SameHost("mailto:ann@remote.example", "https://remote.example/notes/1"))
	require.False(t, SameHost("", ""))
}

// TestSameHost_Edges covers which pairs of addresses count as one server
func TestSameHost_Edges(t *testing.T) {

	check := func(name string, left string, right string, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, SameHost(left, right))
		})
	}

	check("two https addresses on one host", "https://a.example/x", "https://a.example/y", true)
	check("http and https on one host", "http://a.example/x", "https://a.example/y", true)
	check("different hosts", "https://a.example/x", "https://b.example/x", false)
	check("a subdomain is another host", "https://www.a.example/x", "https://a.example/x", false)
	check("a different port is another host", "https://a.example:8443/x", "https://a.example/x", false)
	check("the default port written out is another host", "https://a.example:443/x", "https://a.example/x", false)
	check("capitals make another host", "https://A.example/x", "https://a.example/x", false)
	check("a trailing dot makes another host", "https://a.example./x", "https://a.example/x", false)
	check("sign-in details are not part of the host", "https://a.example@evil.example/x", "https://a.example/x", false)
	check("sign-in details on the same host are ignored", "https://user:pass@a.example/x", "https://a.example/x", true)
	check("an ftp address on the left is refused", "ftp://a.example/x", "https://a.example/x", false)
	check("a javascript address on the left is refused", "javascript:alert(1)", "https://a.example/x", false)
	check("a relative address on the left is refused", "/x", "https://a.example/x", false)
	check("a protocol-relative address on the left is refused", "//a.example/x", "https://a.example/x", false)
	check("an empty left address is refused", "", "", false)
	check("a left address that does not parse is refused", "https://a.example/%zz", "https://a.example/x", false)
	check("a right address that does not parse is refused", "https://a.example/x", "https://a.example/%zz", false)
	check("an empty right address matches nothing", "https://a.example/x", "", false)
	check("an upper case scheme on the left is accepted", "HTTPS://a.example/x", "https://a.example/y", true)

	// Only the left address must be a web address, so these right-hand schemes pass
	check("any scheme on the right is accepted", "https://a.example/x", "ftp://a.example/y", true)
}

// FuzzSameHost confirms a match always means the left address is a web address on the right address's host
func FuzzSameHost(f *testing.F) {

	f.Add("https://a.example/x", "https://a.example/y")
	f.Add("https://a.example@evil.example/x", "https://a.example/x")
	f.Add("", "")
	f.Add("//a.example", "https://a.example")
	f.Add("https://a.example/%zz", "\xff")

	f.Fuzz(func(t *testing.T, left string, right string) {

		if !SameHost(left, right) {
			return
		}

		leftURL, err := url.Parse(left)
		require.NoError(t, err)
		require.Contains(t, []string{"http", "https"}, leftURL.Scheme)
		require.NotEmpty(t, leftURL.Host)

		rightURL, err := url.Parse(right)
		require.NoError(t, err)
		require.Equal(t, rightURL.Host, leftURL.Host)
	})
}
