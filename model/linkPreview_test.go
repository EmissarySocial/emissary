package model

import (
	"testing"
	"time"

	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// TestLinkPreview_Card confirms only a READY preview becomes a card, and fills its required fields
func TestLinkPreview_Card(t *testing.T) {

	failed := LinkPreview{URL: "https://news.example/story", Status: LinkPreviewStatusFailed}
	require.Nil(t, failed.Card())

	ready := LinkPreview{URL: "https://news.example/story?ref=feed", Status: LinkPreviewStatusReady, Title: "A Good Story", AuthorName: "Pat"}
	card := ready.Card()

	require.NotNil(t, card)
	require.Equal(t, "https://news.example/story?ref=feed", card.URL, "with no canonical address the link itself is used")
	require.Equal(t, "link", card.Type)
	require.Len(t, card.Authors, 1)

	// Clients decode authors as an array, so it is never null
	require.NotNil(t, LinkPreview{Status: LinkPreviewStatusReady, Title: "x"}.Card().Authors)
}

// TestLinkPreview_IsFresh confirms a record is usable until it expires
func TestLinkPreview_IsFresh(t *testing.T) {

	now := time.Now()
	require.True(t, LinkPreview{ExpiresAt: now.Add(time.Minute)}.IsFresh(now))
	require.False(t, LinkPreview{ExpiresAt: now.Add(-time.Minute)}.IsFresh(now))
}

// TestLinkPreview_Card_CopiesEveryField confirms each stored field lands in the matching card field.
func TestLinkPreview_Card_CopiesEveryField(t *testing.T) {

	preview := LinkPreview{
		URL:              "https://news.example/story?ref=feed",
		Status:           LinkPreviewStatusReady,
		CardURL:          "https://news.example/story",
		Title:            "A Good Story",
		Description:      "It was good.",
		Image:            "https://news.example/story.jpg",
		ImageWidth:       1200,
		ImageHeight:      630,
		ImageDescription: "A picture of the story",
		ProviderName:     "News Example",
		ProviderURL:      "https://news.example",
		AuthorName:       "Pat",
		AuthorURL:        "https://news.example/pat",
		PublishedAt:      "2026-01-02T03:04:05.000Z",
	}

	card := preview.Card()
	require.NotNil(t, card)

	require.Equal(t, "https://news.example/story", card.URL, "the canonical address wins over the link")
	require.Equal(t, "A Good Story", card.Title)
	require.Equal(t, "It was good.", card.Description)
	require.Equal(t, "link", card.Type)
	require.Equal(t, "Pat", card.AuthorName)
	require.Equal(t, "https://news.example/pat", card.AuthorURL)
	require.Equal(t, "News Example", card.ProviderName)
	require.Equal(t, "https://news.example", card.ProviderURL)
	require.Equal(t, "https://news.example/story.jpg", card.Image)
	require.Equal(t, 1200, card.Width)
	require.Equal(t, 630, card.Height)
	require.Equal(t, "A picture of the story", card.ImageDescription)
	require.Equal(t, "2026-01-02T03:04:05.000Z", card.PublishedAt)
	require.Equal(t, []object.PreviewCardAuthor{{Name: "Pat", URL: "https://news.example/pat"}}, card.Authors)
}

// TestLinkPreview_Card_Status confirms every status other than READY yields no card.
func TestLinkPreview_Card_Status(t *testing.T) {

	for _, status := range []string{"", LinkPreviewStatusFailed, "ready", "Ready", " READY", "PENDING"} {
		preview := LinkPreview{URL: "https://news.example/story", Status: status, Title: "x"}
		require.Nil(t, preview.Card(), "status %q", status)
	}
}

// TestLinkPreview_Card_Authors confirms the author list is filled by AuthorName alone.
func TestLinkPreview_Card_Authors(t *testing.T) {

	// An author URL with no name adds no author, though the card keeps the URL
	urlOnly := LinkPreview{Status: LinkPreviewStatusReady, AuthorURL: "https://news.example/pat"}.Card()
	require.Empty(t, urlOnly.Authors)
	require.Equal(t, "https://news.example/pat", urlOnly.AuthorURL)

	// A name with no URL is still an author
	nameOnly := LinkPreview{Status: LinkPreviewStatusReady, AuthorName: "Pat"}.Card()
	require.Equal(t, []object.PreviewCardAuthor{{Name: "Pat", URL: ""}}, nameOnly.Authors)

	// A READY record with nothing else yields a card with an empty URL
	empty := LinkPreview{Status: LinkPreviewStatusReady}.Card()
	require.Empty(t, empty.URL)
	require.Zero(t, empty.Width)
	require.Zero(t, empty.Height)
}

// TestLinkPreview_IsFresh_Boundaries confirms the expiry instant itself is stale, as is a record with no expiry.
func TestLinkPreview_IsFresh_Boundaries(t *testing.T) {

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	require.False(t, LinkPreview{ExpiresAt: now}.IsFresh(now), "the expiry instant is not fresh")
	require.True(t, LinkPreview{ExpiresAt: now.Add(time.Nanosecond)}.IsFresh(now))
	require.False(t, LinkPreview{}.IsFresh(now), "a zero expiry is long past")
	require.False(t, LinkPreview{}.IsFresh(time.Time{}), "a zero clock against a zero expiry")
	require.True(t, LinkPreview{ExpiresAt: now}.IsFresh(time.Time{}))
}
