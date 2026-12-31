package service

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/stretchr/testify/require"
)

// inboxFeedItemBuilder is an inboxLabelsBuilder whose every document came from a feed
type inboxFeedItemBuilder struct {
	inboxLabelsBuilder
}

// IsFeedItem returns TRUE, because every simulated document is a feed item
func (builder inboxFeedItemBuilder) IsFeedItem(_ string) bool { return true }

// TestUserInbox_SendsTheArticleOfAFeedItem confirms that Send offers a feed item's article, because no
// server answers the item's own id, and offers any other post by its id
func TestUserInbox_SendsTheArticleOfAFeedItem(t *testing.T) {

	const itemID = "https://example.com/feed.xml#0a1b2c3d"
	const articleURL = "https://example.com/articles/1"

	posts := inboxLabelsBuilder{
		url: itemID,
		documents: map[string]streams.Document{
			itemID: streams.NewDocument(map[string]any{"id": itemID, "type": "Article", "url": articleURL, "content": "Post body"}),
		},
	}
	feed := inboxFeedItemBuilder{posts}

	require.Contains(t, renderUserInbox(t, "list-social", feed), `data-share-url="`+articleURL+`"`)
	require.Contains(t, renderUserInbox(t, "browse-document", []any{feed, posts.documents[itemID], ""}), `data-share-url="`+articleURL+`"`)
	require.Contains(t, renderUserInbox(t, "list-social", posts), `data-share-url="`+itemID+`"`)
}
