package service

import (
	"sync"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestNewsFeed_UnreadCounts keeps each Folder's unread count right through mutes, deletes and moves
func TestNewsFeed_UnreadCounts(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)

	folderService := &Folder{}
	newsFeedService := &NewsFeed{folderService: folderService, mutex: &sync.Mutex{}}
	folderService.newsFeedService = newsFeedService

	userID := primitive.NewObjectID()

	// newFolder stores an empty Folder for this User
	newFolder := func(label string) primitive.ObjectID {
		folder := model.NewFolder()
		folder.UserID = userID
		folder.Label = label
		require.NoError(t, folderService.collection(session).Save(&folder, "test"))
		return folder.FolderID
	}

	// unread stores an unread item in a Folder, then counts the Folder
	unread := func(folderID primitive.ObjectID, followingID primitive.ObjectID) model.NewsItem {
		item := model.NewNewsItem()
		item.UserID = userID
		item.FolderID = folderID
		item.Origin.FollowingID = followingID
		item.URL = "https://remote.example/notes/" + primitive.NewObjectID().Hex()
		item.Rank = 1
		require.NoError(t, newsFeedService.collection(session).Save(&item, "test"))
		require.NoError(t, folderService.CalculateUnreadCount(session, userID, folderID))
		return item
	}

	// count reads a Folder's stored unread count
	count := func(s data.Session, folderID primitive.ObjectID) int {
		folder := model.NewFolder()
		require.NoError(t, folderService.LoadByID(s, userID, folderID, &folder))
		return folder.UnreadCount
	}

	t.Run("MutedItemIsRead", func(t *testing.T) {
		folderID := newFolder("muted")
		item := unread(folderID, primitive.NilObjectID)
		require.Equal(t, 1, count(session, folderID))

		require.NoError(t, newsFeedService.MarkMuted(session, &item))
		require.Equal(t, 0, count(session, folderID), "a muted item is not unread")
	})

	t.Run("DeleteRecounts", func(t *testing.T) {
		folderID := newFolder("delete")
		item := unread(folderID, primitive.NilObjectID)
		unread(folderID, primitive.NilObjectID)
		require.Equal(t, 2, count(session, folderID))

		require.NoError(t, newsFeedService.Delete(session, &item, "test"))
		require.Equal(t, 1, count(session, folderID))
	})

	t.Run("DeleteManyRecounts", func(t *testing.T) {
		folderID := newFolder("delete-many")
		followingID := primitive.NewObjectID()
		unread(folderID, followingID)
		unread(folderID, followingID)
		require.Equal(t, 2, count(session, folderID))

		require.NoError(t, newsFeedService.DeleteMany(session, exp.Equal("origin.followingId", followingID), "test"))
		require.Equal(t, 0, count(session, folderID))
	})

	t.Run("MoveRecountsTheFolderLeft", func(t *testing.T) {
		from := newFolder("from")
		to := newFolder("to")
		followingID := primitive.NewObjectID()
		unread(from, followingID)
		unread(from, followingID)
		require.Equal(t, 2, count(session, from))

		require.NoError(t, newsFeedService.UpdateNewsFeedFolders(session, userID, followingID, to))
		require.Equal(t, 0, count(session, from), "the Folder the items left is recounted")
		require.Equal(t, 2, count(session, to))
	})
}
