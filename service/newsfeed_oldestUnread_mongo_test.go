package service

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestNewsFeed_LoadOldestUnread skips items already read, against a real MongoDB
func TestNewsFeed_LoadOldestUnread(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)
	service := &NewsFeed{}

	userID := primitive.NewObjectID()
	now := time.Now().Unix()

	save := func(createDate int64, read bool) model.NewsItem {
		item := model.NewNewsItem()
		item.UserID = userID
		item.URL = "https://remote.example/notes/" + primitive.NewObjectID().Hex()
		if read {
			item.MarkRead()
		}
		require.NoError(t, service.collection(session).Save(&item, "test"))

		// Save stamps createDate, so set the age afterwards
		update, err := database.Collection("NewsFeed").UpdateByID(t.Context(), item.NewsItemID, map[string]any{"$set": map[string]any{"createDate": createDate}})
		require.NoError(t, err)
		require.Equal(t, int64(1), update.MatchedCount, "the age is set on the stored item")
		return item
	}

	save(now-300, true) // The oldest item, already read
	oldestUnread := save(now-200, false)
	save(now-100, false)

	t.Run("SkipsReadItems", func(t *testing.T) {
		result := model.NewNewsItem()
		require.NoError(t, service.LoadOldestUnread(session, userID, &result))
		require.Equal(t, oldestUnread.NewsItemID, result.NewsItemID)
	})

	t.Run("NothingUnread", func(t *testing.T) {
		result := model.NewNewsItem()
		err := service.LoadOldestUnread(session, primitive.NewObjectID(), &result)
		require.True(t, derp.IsNotFound(err))
	})
}
