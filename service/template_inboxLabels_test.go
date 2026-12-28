package service

import (
	"bytes"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/metadata"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
)

// inboxLabelsBuilder is the smallest dot that the newsfeed and browse views render against
type inboxLabelsBuilder struct {
	url       string
	documents map[string]streams.Document
}

// IsFeedItem returns FALSE, because every simulated document is an ActivityPub post
func (builder inboxLabelsBuilder) IsFeedItem(_ string) bool { return false }

// MayPlay returns FALSE, because no simulated document has a player
func (builder inboxLabelsBuilder) MayPlay(_ string, _ bool) bool { return false }

// inboxLabelsQuery stands in for the Inbox QueryBuilder, returning one NewsItem per document
type inboxLabelsQuery struct {
	items sliceof.Object[model.NewsItem]
}

// Top6 returns the same simulated query
func (query inboxLabelsQuery) Top6() inboxLabelsQuery { return query }

// ByPublishDate returns the same simulated query
func (query inboxLabelsQuery) ByPublishDate() inboxLabelsQuery { return query }

// Reverse returns the same simulated query
func (query inboxLabelsQuery) Reverse() inboxLabelsQuery { return query }

// Slice returns the simulated NewsItems
func (query inboxLabelsQuery) Slice() (sliceof.Object[model.NewsItem], error) {
	return query.items, nil
}

// Inbox returns one primary-origin NewsItem for each simulated document
func (builder inboxLabelsBuilder) Inbox() (inboxLabelsQuery, error) {

	items := make(sliceof.Object[model.NewsItem], 0, len(builder.documents))

	for url := range builder.documents {
		items = append(items, model.NewsItem{URL: url, StateID: "UNREAD", Origin: model.OriginLink{Type: model.OriginTypePrimary}})
	}

	return inboxLabelsQuery{items: items}, nil
}

// ActivityStream returns a simulated document, or an empty one for a server that did not answer
func (builder inboxLabelsBuilder) ActivityStream(url string) streams.Document {

	if document, exists := builder.documents[url]; exists {
		return document
	}

	return streams.NilDocument()
}

// ActivityStreamCollection returns no replies
func (builder inboxLabelsBuilder) ActivityStreamCollection(string) sliceof.String {
	return sliceof.String{}
}

// QueryParam returns the simulated ?url, and nothing for any other parameter
func (builder inboxLabelsBuilder) QueryParam(name string) string {

	if name == "url" {
		return builder.url
	}

	return ""
}

// CanReplyTo returns TRUE, as for a post that accepts replies
func (builder inboxLabelsBuilder) CanReplyTo(string) bool {
	return true
}

// renderUserInbox executes one view of the user-inbox Template against the stub builder
func renderUserInbox(t *testing.T, view string, data any) string {

	t.Helper()

	templateService := loadProfileTabsTemplates(t, nil)
	inbox, exists := templateService.templatePrep["user-inbox"]
	require.True(t, exists, "user-inbox is not loaded")

	var buffer bytes.Buffer
	require.NoError(t, inbox.HTMLTemplate.ExecuteTemplate(&buffer, view, data))

	return buffer.String()
}

// inboxLabelsDocument returns a simulated post carrying the given label set
func inboxLabelsDocument(id string, labels metadata.LabelSet) streams.Document {
	return streams.NewDocument(
		map[string]any{
			"id":           id,
			"type":         "Note",
			"content":      "Post body",
			"attributedTo": map[string]any{"id": "https://example.com/users/amy", "type": "Person", "name": "Amy"},
		},
		streams.WithLabels(labels),
	)
}

// inboxLabelsAnnotated is a label set from one ADMIN-tier and one USER-tier LABEL rule
var inboxLabelsAnnotated = metadata.LabelSet{
	{Value: "QA flagged"},
	{Value: "My label", Href: "/@me/settings/rule-edit?ruleId=0123456789abcdef01234567"},
}

// TestUserInbox_ShowsLabelAnnotations confirms that every view of a post draws its LABEL rules as chips (BUG-004374)
func TestUserInbox_ShowsLabelAnnotations(t *testing.T) {

	const url = "https://example.com/posts/1"

	builder := inboxLabelsBuilder{
		url:       url,
		documents: map[string]streams.Document{url: inboxLabelsDocument(url, inboxLabelsAnnotated)},
	}

	views := map[string]string{
		"list-social":       renderUserInbox(t, "list-social", builder),
		"browse-tree-reply": renderUserInbox(t, "browse-tree-reply", builder),
		"browse-document":   renderUserInbox(t, "browse-document", []any{builder, builder.documents[url], ""}),
	}

	for view, html := range views {
		t.Run(view, func(t *testing.T) {
			require.Contains(t, html, "Post body", "the post itself is drawn")
			require.Contains(t, html, `<span class="warning tag">QA flagged</span>`, "an ADMIN-tier label is text only")
			require.Contains(t, html, `<a href="/@me/settings/rule-edit?ruleId=0123456789abcdef01234567" class="warning tag"`, "a USER-tier label links to its rule")
		})
	}
}

// TestUserInbox_NoChipsWithoutLabels confirms that a post no LABEL rule matches draws no chip
func TestUserInbox_NoChipsWithoutLabels(t *testing.T) {

	const url = "https://example.com/posts/1"

	builder := inboxLabelsBuilder{
		url:       url,
		documents: map[string]streams.Document{url: inboxLabelsDocument(url, nil)},
	}

	views := map[string]string{
		"list-social":       renderUserInbox(t, "list-social", builder),
		"browse-tree-reply": renderUserInbox(t, "browse-tree-reply", builder),
		"browse-document":   renderUserInbox(t, "browse-document", []any{builder, builder.documents[url], ""}),
	}

	for view, html := range views {
		t.Run(view, func(t *testing.T) {
			require.Contains(t, html, "Post body", "the post itself is drawn")
			require.NotContains(t, html, "warning tag")
		})
	}
}
