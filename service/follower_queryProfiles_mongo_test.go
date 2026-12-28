package service

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestFollower_QueryProfilesByUser fills a page with profile followers, skipping email subscribers in the query
func TestFollower_QueryProfilesByUser(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)
	service := NewFollower()

	userID := primitive.NewObjectID()
	now := time.Now().UnixMilli()

	save := func(profileURL string, stateID string, createDate int64) model.Follower {
		follower := model.NewFollower()
		follower.ParentType = model.FollowerTypeUser
		follower.ParentID = userID
		follower.StateID = stateID
		follower.Actor.ProfileURL = profileURL
		require.NoError(t, service.collection(session).Save(&follower, "test"))

		// Save stamps createDate, so set the age afterwards
		update, err := database.Collection("Follower").UpdateByID(t.Context(), follower.FollowerID, map[string]any{"$set": map[string]any{"createDate": createDate}})
		require.NoError(t, err)
		require.Equal(t, int64(1), update.MatchedCount, "the age is set on the stored follower")
		return follower
	}

	// The two newest are an email subscriber and a pending follower, which the page must skip
	oldest := save("https://remote.example/@oldest", model.FollowerStateActive, now-5000)
	middle := save("https://remote.example/@middle", model.FollowerStateActive, now-4000)
	newest := save("https://remote.example/@newest", model.FollowerStateActive, now-3000)
	save("", model.FollowerStateActive, now-2000)
	save("https://remote.example/@pending", model.FollowerStatePending, now-1000)

	ids := func(followers []model.Follower) []primitive.ObjectID {
		result := make([]primitive.ObjectID, len(followers))
		for index, follower := range followers {
			result[index] = follower.FollowerID
		}
		return result
	}

	t.Run("FullPage", func(t *testing.T) {
		result, err := service.QueryProfilesByUser(session, userID, exp.All(), 2)
		require.NoError(t, err)
		require.Equal(t, []primitive.ObjectID{newest.FollowerID, middle.FollowerID}, ids(result), "the email subscriber takes no place on the page")
	})

	// The next page starts after the middle follower's date, as its cursor says
	t.Run("NextPage", func(t *testing.T) {
		result, err := service.QueryProfilesByUser(session, userID, exp.LessThan("createDate", now-4000), 2)
		require.NoError(t, err)
		require.Equal(t, []primitive.ObjectID{oldest.FollowerID}, ids(result))
	})
}
