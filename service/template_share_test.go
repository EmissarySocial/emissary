package service

import (
	"bytes"
	"strings"
	"testing"

	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
)

// shareBuilder simulates the parts of the Inbox and Stream builders that the share templates read
type shareBuilder struct {
	values map[string]string
	links  sliceof.String
}

// QueryParam returns the simulated query parameter
func (builder shareBuilder) QueryParam(name string) string {
	return builder.values[name]
}

// GetString returns the simulated builder argument
func (builder shareBuilder) GetString(name string) string {
	return builder.values[name]
}

// LinkingPostIDs returns the simulated linking posts
func (builder shareBuilder) LinkingPostIDs(_ string) sliceof.String {
	return builder.links
}

// TestInboxShare_SendButton confirms the OS share menu button is labeled Send, and sends the URL it is given
func TestInboxShare_SendButton(t *testing.T) {

	html := renderInboxTemplate(t, "share-button", "https://blog.example/articles/1?a=1&b=2")

	require.Contains(t, html, `data-share-url="https://blog.example/articles/1?a=1&amp;b=2"`)
	require.Contains(t, html, "Send")
	require.NotContains(t, html, "Share</button>")
}

// TestInboxLinks_TreeListsEveryLink confirms each linking post loads as a reply card, by its escaped ID
func TestInboxLinks_TreeListsEveryLink(t *testing.T) {

	html := renderInboxTemplate(t, "browse-tree-links", shareBuilder{
		values: map[string]string{"url": "https://blog.example/articles/1"},
		links:  sliceof.String{"https://social.example/notes/1", "https://local.example/notes/2#x"},
	})

	require.Contains(t, html, `hx-get="/@me/newsfeed/browse-tree-reply?url=https%3A%2F%2Fsocial.example%2Fnotes%2F1"`)
	require.Contains(t, html, `hx-get="/@me/newsfeed/browse-tree-reply?url=https%3A%2F%2Flocal.example%2Fnotes%2F2%23x"`)
	require.Equal(t, 2, strings.Count(html, "Loading Post"))
}

// TestInboxLinks_TreeWithNoLinks confirms an article no post links to draws nothing
func TestInboxLinks_TreeWithNoLinks(t *testing.T) {

	html := renderInboxTemplate(t, "browse-tree-links", shareBuilder{links: sliceof.NewString()})
	require.Empty(t, strings.TrimSpace(html))
}

// TestOutboxShare_ComposerNamesThePage confirms the composer starts with the page's title and address, escaped
func TestOutboxShare_ComposerNamesThePage(t *testing.T) {

	templateService := loadProfileTabsTemplates(t, nil)
	share, exists := templateService.templatePrep["outbox-share"]
	require.True(t, exists, "outbox-share is not loaded")

	var buffer bytes.Buffer
	require.NoError(t, share.HTMLTemplate.ExecuteTemplate(&buffer, "create", shareBuilder{values: map[string]string{
		"postTo":      "/@me/newsfeed/share?url=x",
		"sharedUrl":   "https://blog.example/articles/1",
		"sharedTitle": `<script>alert("x")</script> Title`,
	}}))

	html := buffer.String()
	require.Contains(t, html, `hx-post="/@me/newsfeed/share?url=x&amp;templateId=outbox-share"`)
	require.Contains(t, html, "<p>https://blog.example/articles/1</p>")
	require.Contains(t, html, "&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt; Title")
	require.NotContains(t, html, "<script>alert")
}

// TestOutboxShare_ComposerWithoutTitle confirms a page with no title starts with its address alone
func TestOutboxShare_ComposerWithoutTitle(t *testing.T) {

	templateService := loadProfileTabsTemplates(t, nil)
	share := templateService.templatePrep["outbox-share"]

	var buffer bytes.Buffer
	require.NoError(t, share.HTMLTemplate.ExecuteTemplate(&buffer, "create", shareBuilder{values: map[string]string{
		"sharedUrl": "https://blog.example/articles/1",
	}}))

	require.Equal(t, 2, strings.Count(buffer.String(), "<p>"), "an empty line to write in, and the address")
}
