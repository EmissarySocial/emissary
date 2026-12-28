package model

import (
	"testing"

	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestUser_GetJSONLD_EscapesProfileLinks publishes a profile address as text, never as markup,
// and shows it the same way the Mastodon API does
func TestUser_GetJSONLD_EscapesProfileLinks(t *testing.T) {

	user := NewUser()
	user.Links = append(user.Links, PersonLink{
		Name:       "Website",
		ProfileURL: `https://evil.example/"><script>alert(1)</script>`,
	})

	attachments, ok := user.GetJSONLD()[vocab.PropertyAttachment].([]mapof.Any)
	require.True(t, ok)
	require.Len(t, attachments, 1)

	value := attachments[0].GetString("value")
	require.NotContains(t, value, "<script>")
	require.NotContains(t, value, `"><`)
	require.Contains(t, value, `&#34;&gt;&lt;script&gt;`)

	// The actor document and the Mastodon API render the link identically
	require.Equal(t, user.tootFields()[0].Value, value)
}

// TestProfileLinkHTML keeps an ordinary address readable and clickable
func TestProfileLinkHTML(t *testing.T) {

	require.Equal(t,
		`<a href="https://example.com/about?a=1&amp;b=2" rel="me nofollow noopener" translate="no">https://example.com/about?a=1&amp;b=2</a>`,
		profileLinkHTML("https://example.com/about?a=1&b=2"),
	)
}
