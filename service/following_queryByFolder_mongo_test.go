package service

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data/option"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestFollowing_QueryByFolderAndExp lists a Folder's follows newest first, so date cursors page it correctly
func TestFollowing_QueryByFolderAndExp(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)
	service := NewFollowing()

	userID := primitive.NewObjectID()
	folderID := primitive.NewObjectID()
	now := time.Now().UnixMilli()

	// Labels run the other way from age, so a label sort cannot pass for a date sort
	save := func(label string, createDate int64) model.Following {
		following := model.NewFollowing()
		following.UserID = userID
		following.FolderID.Set(folderID)
		following.Label = label
		following.URL = "https://remote.example/@" + label
		require.NoError(t, service.collection(session).Save(&following, "test"))

		// Save stamps createDate, so set the age afterwards
		update, err := database.Collection("Following").UpdateByID(t.Context(), following.FollowingID, map[string]any{"$set": map[string]any{"createDate": createDate}})
		require.NoError(t, err)
		require.Equal(t, int64(1), update.MatchedCount, "the age is set on the stored follow")
		return following
	}

	oldest := save("alice", now-3000)
	middle := save("bob", now-2000)
	newest := save("carol", now-1000)

	ids := func(summaries []model.FollowingSummary) []primitive.ObjectID {
		result := make([]primitive.ObjectID, len(summaries))
		for index, summary := range summaries {
			result[index] = summary.FollowingID
		}
		return result
	}

	t.Run("NewestFirst", func(t *testing.T) {
		result, err := service.QueryByFolderAndExp(session, userID, folderID, exp.All())
		require.NoError(t, err)
		require.Equal(t, []primitive.ObjectID{newest.FollowingID, middle.FollowingID, oldest.FollowingID}, ids(result))
	})

	t.Run("PagesByDate", func(t *testing.T) {

		// The first page of two ends at the middle follow, and the next page starts after it
		first, err := service.QueryByFolderAndExp(session, userID, folderID, exp.All(), option.MaxRows(2))
		require.NoError(t, err)
		require.Equal(t, []primitive.ObjectID{newest.FollowingID, middle.FollowingID}, ids(first))

		next, err := service.QueryByFolderAndExp(session, userID, folderID, exp.LessThan("createDate", first[len(first)-1].GetRank()))
		require.NoError(t, err)
		require.Equal(t, []primitive.ObjectID{oldest.FollowingID}, ids(next))
	})
}
