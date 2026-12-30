package mastodon

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// TestMarkMentionLinks_EmptyAcct leaves a lone "@" alone when a mention has no account name
func TestMarkMentionLinks_EmptyAcct(t *testing.T) {
	mentions := []object.StatusMention{{ID: "u_x", Username: "", URL: "https://remote.example/users/x", Acct: ""}}
	require.Equal(t, "meet @ noon", markMentionLinks("meet @ noon", mentions))
}

// TestMentionsForDocument_SameUsername gives two people with one username their own links
func TestMentionsForDocument_SameUsername(t *testing.T) {

	document := streams.NewDocument(map[string]any{
		"id":   "https://a.example/notes/1",
		"type": "Note",
		"content": `<p><a href="https://a.example/@ann">@<span>ann</span></a> ` +
			`<a href="https://b.example/@ann">@<span>ann</span></a></p>`,
		"tag": []any{
			map[string]any{"type": "Mention", "href": "https://a.example/users/ann", "name": "@ann@a.example"},
			map[string]any{"type": "Mention", "href": "https://b.example/users/ann", "name": "@ann@b.example"},
		},
	})

	mentions := mentionsForDocument(document)

	require.Len(t, mentions, 2)
	require.Equal(t, "https://a.example/@ann", mentions[0].URL)
	require.Equal(t, "https://b.example/@ann", mentions[1].URL, "the second Ann keeps her own server's link")
}
