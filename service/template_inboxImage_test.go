package service

import (
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// inboxImageResult is the smallest dot that the search-post view renders against
type inboxImageResult struct {
	Document streams.Document
	PageURL  string
	URL      string
	Date     int64
}

// TestUserInbox_DrawsEachPictureOnce confirms that a card draws a post's image only when its text holds no picture
func TestUserInbox_DrawsEachPictureOnce(t *testing.T) {

	const url = "https://example.com/posts/1"
	const inline = `<img src="https://example.com/picture.png">`

	tests := []struct {
		name    string
		content string
		summary string
	}{
		{name: "picture in the content", content: inline},
		{name: "plain content", content: "Post body"},
		{name: "no text"},
		{name: "plain summary", summary: "Post summary"},
		{name: "plain summary, picture in the content", summary: "Post summary", content: inline},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {

			document := streams.NewDocument(mapof.Any{
				"id":           url,
				"type":         "Article",
				"name":         "Observatory",
				"content":      test.content,
				"summary":      test.summary,
				"image":        mapof.Any{"type": "Image", "url": "https://example.com/picture.png"},
				"attributedTo": mapof.Any{"id": "https://example.com", "type": "Person", "name": "Amy"},
			})

			builder := inboxLabelsBuilder{url: url, documents: map[string]streams.Document{url: document}}
			message := model.NewsItem{URL: url, StateID: "UNREAD", Origin: model.OriginLink{Type: model.OriginTypePrimary}}
			result := inboxImageResult{Document: document, URL: url, Date: time.Now().Unix()}

			count := func(html string) int { return strings.Count(html, "picture.png") }

			require.Equal(t, 1, count(renderUserInbox(t, "list-social", builder)), "list-social")
			require.Equal(t, 1, count(renderUserInbox(t, "search-post", result)), "search-post")
			require.Equal(t, 1, count(renderUserInbox(t, "list-magazine", []any{builder, message})), "list-magazine")
		})
	}
}
