package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestLoadReadPosition answers the item an app marked as last read, not the first unread one after it
func TestLoadReadPosition(t *testing.T) {

	// Step 1: A domain, and five unread items in the User's feed
	factory, session, auth := newSearchTestFactory(t)
	newsFeed := factory.NewsFeed()

	items := make([]model.NewsItem, 5)

	for index := range items {
		items[index] = model.NewNewsItem()
		items[index].UserID = auth.UserID
		items[index].Rank = int64(index + 1)
		require.NoError(t, session.Collection("NewsFeed").Save(&items[index], "Fixture"))
	}

	position := func() (string, error) {
		message := model.NewNewsItem()
		err := newsFeed.LoadReadPosition(session, auth.UserID, &message)
		return message.NewsItemID.Hex(), err
	}

	// Step 2: Nothing read yet, so there is no position
	_, err := position()
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))

	// Step 3: The app marks the third item as last read, and gets that same item back
	require.NoError(t, markHomeRead(session, newsFeed, auth.UserID, items[2].NewsItemID.Hex()))

	found, err := position()
	require.NoError(t, err)
	require.Equal(t, items[2].NewsItemID.Hex(), found, "the marker the app posted, not the next unread item")

	// Step 4: RULE: Reading the fifth item on its own does not move the position past the unread fourth
	require.NoError(t, newsFeed.MarkRead(session, &items[4]))

	found, err = position()
	require.NoError(t, err)
	require.Equal(t, items[2].NewsItemID.Hex(), found)

	// Step 5: With everything read, the position is the newest item
	require.NoError(t, markHomeRead(session, newsFeed, auth.UserID, items[4].NewsItemID.Hex()))

	found, err = position()
	require.NoError(t, err)
	require.Equal(t, items[4].NewsItemID.Hex(), found)

	// You are here
}
