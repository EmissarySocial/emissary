package service

import (
	"testing"

	"github.com/EmissarySocial/hannibal/metadata"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/stretchr/testify/require"
)

// inboxHiddenBuilder is the browse-modal dot, extended with ?reveal and with posts that the
// viewer's rules refused before fetching them
type inboxHiddenBuilder struct {
	inboxLabelsBuilder
	reveal  bool
	refused map[string]bool
}

// ActivityStream returns a simulated post, or the labeled empty document asrules returns for a refusal
func (builder inboxHiddenBuilder) ActivityStream(url string) streams.Document {

	if builder.refused[url] {
		return streams.NilDocument(streams.WithLabels(inboxHiddenLabels))
	}

	return builder.inboxLabelsBuilder.ActivityStream(url)
}

// QueryParam returns the simulated ?url and ?reveal
func (builder inboxHiddenBuilder) QueryParam(name string) string {

	if (name == "reveal") && builder.reveal {
		return "true"
	}

	return builder.inboxLabelsBuilder.QueryParam(name)
}

// inboxHiddenLabels is the verdict of a MUTE rule
var inboxHiddenLabels = metadata.LabelSet{{Value: "Muted by your rules", IsHidden: true}}

// inboxHiddenPost returns a simulated post with its own body text, replying to inReplyTo
func inboxHiddenPost(id string, body string, inReplyTo string, labels metadata.LabelSet) streams.Document {

	value := map[string]any{
		"id":           id,
		"type":         "Note",
		"content":      body,
		"attributedTo": map[string]any{"id": "https://example.com/users/amy", "type": "Person", "name": "Amy"},
	}

	if inReplyTo != "" {
		value["inReplyTo"] = inReplyTo
	}

	return streams.NewDocument(value, streams.WithLabels(labels))
}

const (
	inboxHiddenGrandparent = "https://example.com/posts/1"
	inboxHiddenParent      = "https://example.com/posts/2"
	inboxHiddenSelected    = "https://example.com/posts/3"
)

// renderBrowseParent renders the selected post's thread, as browse-tree does
func renderBrowseParent(t *testing.T, builder inboxHiddenBuilder) string {
	t.Helper()
	return renderUserInbox(t, "browse-parent", []any{builder, builder.ActivityStream(builder.url), ""})
}

// newInboxHiddenBuilder returns a thread of three posts, with the given labels on each
func newInboxHiddenBuilder(grandparent, parent, selected metadata.LabelSet) inboxHiddenBuilder {
	return inboxHiddenBuilder{
		inboxLabelsBuilder: inboxLabelsBuilder{
			url: inboxHiddenSelected,
			documents: map[string]streams.Document{
				inboxHiddenGrandparent: inboxHiddenPost(inboxHiddenGrandparent, "Grandparent body", "", grandparent),
				inboxHiddenParent:      inboxHiddenPost(inboxHiddenParent, "Parent body", inboxHiddenGrandparent, parent),
				inboxHiddenSelected:    inboxHiddenPost(inboxHiddenSelected, "Selected body", inboxHiddenParent, selected),
			},
		},
	}
}

// TestUserInbox_HiddenSelectedPost confirms the selected post shows a placeholder when the viewer's
// rules hide it, and its body only when the request reveals it
func TestUserInbox_HiddenSelectedPost(t *testing.T) {

	builder := newInboxHiddenBuilder(nil, nil, inboxHiddenLabels)

	html := renderBrowseParent(t, builder)
	require.NotContains(t, html, "Selected body")
	require.Contains(t, html, "Muted by your rules")
	require.Contains(t, html, "browse-tree?url=https%3A%2F%2Fexample.com%2Fposts%2F3&reveal=true")
	require.Contains(t, html, "Parent body", "the visible thread above it is still drawn")

	builder.reveal = true
	html = renderBrowseParent(t, builder)
	require.Contains(t, html, "Selected body")
}

// TestUserInbox_HiddenParent confirms a hidden parent shows a placeholder even when the request
// reveals the selected post, and the climb continues above a parent that was loaded
func TestUserInbox_HiddenParent(t *testing.T) {

	builder := newInboxHiddenBuilder(nil, inboxHiddenLabels, nil)
	builder.reveal = true

	html := renderBrowseParent(t, builder)
	require.NotContains(t, html, "Parent body")
	require.Contains(t, html, "Replying to a hidden post")
	require.Contains(t, html, "browse-tree?url=https%3A%2F%2Fexample.com%2Fposts%2F2&reveal=true")
	require.Contains(t, html, "Grandparent body")
	require.Contains(t, html, "Selected body")
}

// TestUserInbox_RefusedParent confirms a parent refused before its fetch shows a placeholder for its
// URL, and the climb ends there because nothing above it is known
func TestUserInbox_RefusedParent(t *testing.T) {

	builder := newInboxHiddenBuilder(nil, nil, nil)
	builder.refused = map[string]bool{inboxHiddenParent: true}

	html := renderBrowseParent(t, builder)
	require.Contains(t, html, "Replying to a hidden post")
	require.Contains(t, html, "browse-tree?url=https%3A%2F%2Fexample.com%2Fposts%2F2&reveal=true")
	require.NotContains(t, html, "Grandparent body")
	require.Contains(t, html, "Selected body")
}

// TestUserInbox_VisibleThread confirms a thread with no hidden posts draws every post and names each author
func TestUserInbox_VisibleThread(t *testing.T) {

	html := renderBrowseParent(t, newInboxHiddenBuilder(nil, nil, nil))

	require.Contains(t, html, "Grandparent body")
	require.Contains(t, html, "Parent body")
	require.Contains(t, html, "Selected body")
	require.Contains(t, html, "Replying to Amy")
	require.NotContains(t, html, "hidden post")
}
