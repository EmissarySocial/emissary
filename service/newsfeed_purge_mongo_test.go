package service

import (
	"math"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	querysync "github.com/EmissarySocial/emissary/queries/sync"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestNewsFeed_PurgeByUserID removes only a User's live rows that arrived before the cutoff, and
// recounts the User's Folders, against a real MongoDB
func TestNewsFeed_PurgeByUserID(t *testing.T) {

	database, session, _ := svcbNewSession(t)
	require.NoError(t, querysync.NewsFeed(t.Context(), database))

	newsFeedService := NewNewsFeed()
	folderService := NewFolder()
	newsFeedService.folderService = &folderService
	folderService.newsFeedService = &newsFeedService

	userID := primitive.NewObjectID()
	otherUserID := primitive.NewObjectID()

	// newFolder stores an empty Folder for a User
	newFolder := func(owner primitive.ObjectID) primitive.ObjectID {
		folder := model.NewFolder()
		folder.UserID = owner
		require.NoError(t, folderService.collection(session).Save(&folder, "test"))
		return folder.FolderID
	}

	folderID := newFolder(userID)
	otherFolderID := newFolder(otherUserID)

	now := time.Now()
	arrivedLongAgo := now.AddDate(0, 0, -200).UnixMilli()
	cutoff := now.AddDate(0, 0, -180).UnixMilli()

	// save stores an item, then sets its arrival date, which Save always stamps as now
	save := func(owner primitive.ObjectID, folder primitive.ObjectID, readDate int64, createDate int64) primitive.ObjectID {
		item := model.NewNewsItem()
		item.UserID = owner
		item.FolderID = folder
		item.URL = "https://example.com/notes/" + primitive.NewObjectID().Hex()
		item.ReadDate = readDate
		require.NoError(t, newsFeedService.collection(session).Save(&item, "test"))

		_, err := database.Collection("NewsFeed").UpdateOne(t.Context(), bson.M{"_id": item.NewsItemID}, bson.M{"$set": bson.M{"createDate": createDate}})
		require.NoError(t, err)
		return item.NewsItemID
	}

	save(userID, folderID, math.MaxInt64, arrivedLongAgo)                         // Old and unread: purged
	save(userID, folderID, now.Unix(), arrivedLongAgo)                            // Old and read: purged
	save(userID, primitive.NilObjectID, math.MaxInt64, arrivedLongAgo)            // Old, from a followed hashtag, in no Folder: purged
	recent := save(userID, folderID, math.MaxInt64, now.UnixMilli())              // Arrived today: kept
	edge := save(userID, folderID, math.MaxInt64, cutoff)                         // Arrived at the cutoff: kept
	otherUsers := save(otherUserID, otherFolderID, math.MaxInt64, arrivedLongAgo) // Another User's: kept
	softDeleted := save(userID, folderID, math.MaxInt64, arrivedLongAgo)          // Soft-deleted: left for RecycleDomain
	_, err := database.Collection("NewsFeed").UpdateOne(t.Context(), bson.M{"_id": softDeleted}, bson.M{"$set": bson.M{"deleteDate": now.UnixMilli()}})
	require.NoError(t, err)

	// unreadCount returns the count stored on a Folder
	unreadCount := func(folder primitive.ObjectID) int {
		result := model.NewFolder()
		require.NoError(t, folderService.collection(session).Load(exp.Equal("_id", folder), &result))
		return result.UnreadCount
	}

	require.NoError(t, folderService.CalculateUnreadCount(session, userID, folderID))
	require.Equal(t, 3, unreadCount(folderID))

	// Purge, and read back what is left
	require.NoError(t, newsFeedService.PurgeByUserID(session, userID, cutoff))

	cursor, err := database.Collection("NewsFeed").Find(t.Context(), bson.M{})
	require.NoError(t, err)

	remaining := []model.NewsItem{}
	require.NoError(t, cursor.All(t.Context(), &remaining))

	remainingIDs := []primitive.ObjectID{}
	for _, item := range remaining {
		remainingIDs = append(remainingIDs, item.NewsItemID)
	}

	require.ElementsMatch(t, []primitive.ObjectID{recent, edge, otherUsers, softDeleted}, remainingIDs)
	require.Equal(t, 2, unreadCount(folderID), "the Folder is recounted")

	// A second run finds nothing more to remove
	require.NoError(t, newsFeedService.PurgeByUserID(session, userID, cutoff))
	count, err := database.Collection("NewsFeed").CountDocuments(t.Context(), bson.M{})
	require.NoError(t, err)
	require.Equal(t, int64(4), count)

	// The filter names deleteDate, so the partial userId + folderId + createDate index can serve it
	var explain bson.M
	err = database.RunCommand(t.Context(), bson.D{
		{Key: "explain", Value: bson.D{
			{Key: "find", Value: "NewsFeed"},
			{Key: "filter", Value: bson.M{
				"userId":     userID,
				"createDate": bson.M{"$lt": cutoff},
				"deleteDate": 0,
			}},
		}},
	}).Decode(&explain)
	require.NoError(t, err)
	require.Contains(t, bsonString(explain["queryPlanner"]), "idx_NewsFeed_User_CreateDate")
}

// bsonString renders a decoded BSON value as extended JSON, for searching
func bsonString(value any) string {
	result, _ := bson.MarshalExtJSON(bson.M{"value": value}, false, false) // A failure leaves "", which the caller's Contains then reports
	return string(result)
}
