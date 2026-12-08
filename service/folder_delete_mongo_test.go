package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests run against the local replica set, because moving a Folder's
// records is a raw MongoDB update that no fake collection accepts (BUG-316).

// folderDeleteFixture is a Folder service wired to a real database, with one User and two Folders
type folderDeleteFixture struct {
	service  *Folder
	session  data.Session
	userID   primitive.ObjectID
	personal model.Folder
	news     model.Folder
}

// newFolderDeleteFixture returns a fixture whose network-facing services are nil, so
// anything that would send an Undo of a Follow panics instead.
func newFolderDeleteFixture(t *testing.T) folderDeleteFixture {

	t.Helper()

	_, session := newReplicaSetSession(t)

	followingService := NewFollowing()
	newsFeedService := NewNewsFeed()

	service := NewFolder()
	service.followingService = &followingService
	service.newsFeedService = &newsFeedService
	followingService.folderService = &service

	// Two Folders, ranked so that Personal is this User's default
	userID := primitive.NewObjectID()
	personal := newTestFolder(userID, "Personal", 1)
	news := newTestFolder(userID, "News", 2)
	require.NoError(t, session.Collection("Folder").Save(&personal, "Fixture"))
	require.NoError(t, session.Collection("Folder").Save(&news, "Fixture"))

	return folderDeleteFixture{service: &service, session: session, userID: userID, personal: personal, news: news}
}

// saveFollowing files a new Following in the provided Folder
func (fixture folderDeleteFixture) saveFollowing(t *testing.T, folder model.Folder) model.Following {

	t.Helper()

	following := model.NewFollowing()
	following.UserID = fixture.userID
	following.FolderID.Set(folder.FolderID)
	following.Folder = folder.Label
	following.Status = model.FollowingStatusSuccess
	require.NoError(t, fixture.session.Collection("Following").Save(&following, "Fixture"))

	return following
}

// saveNewsItem files a new NewsItem in the provided Folder
func (fixture folderDeleteFixture) saveNewsItem(t *testing.T, folder model.Folder) model.NewsItem {

	t.Helper()

	newsItem := model.NewNewsItem()
	newsItem.UserID = fixture.userID
	newsItem.FolderID = folder.FolderID
	require.NoError(t, fixture.session.Collection("NewsFeed").Save(&newsItem, "Fixture"))

	return newsItem
}

// TestFolderDelete_MovesFollowsAndPosts deletes a Folder that holds follows and posts
func TestFolderDelete_MovesFollowsAndPosts(t *testing.T) {

	fixture := newFolderDeleteFixture(t)
	first := fixture.saveFollowing(t, fixture.personal)
	second := fixture.saveFollowing(t, fixture.personal)
	newsItem := fixture.saveNewsItem(t, fixture.personal)

	// Delete the default Folder
	require.NoError(t, fixture.service.Delete(fixture.session, &fixture.personal, "Test"))

	// Both follows are still active, filed in the remaining Folder
	for _, followingID := range []primitive.ObjectID{first.FollowingID, second.FollowingID} {
		following := model.NewFollowing()
		require.NoError(t, fixture.session.Collection("Following").Load(exp.Equal("_id", followingID), &following))
		require.Zero(t, following.DeleteDate, "the follow must not be deleted")
		require.Equal(t, model.FollowingStatusSuccess, following.Status)
		require.Equal(t, fixture.news.FolderID, following.FolderID.Value())
		require.Equal(t, "News", following.Folder)
	}

	// The post moved with them
	moved := model.NewNewsItem()
	require.NoError(t, fixture.session.Collection("NewsFeed").Load(exp.Equal("_id", newsItem.NewsItemID), &moved))
	require.Zero(t, moved.DeleteDate, "the post must not be deleted")
	require.Equal(t, fixture.news.FolderID, moved.FolderID)

	// The Folder itself is gone
	deleted := model.NewFolder()
	err := fixture.service.LoadByID(fixture.session, fixture.userID, fixture.personal.FolderID, &deleted)
	require.True(t, derp.IsNotFound(err))
}

// TestFolderDelete_LastFolder refuses to delete the only Folder a User has left
func TestFolderDelete_LastFolder(t *testing.T) {

	fixture := newFolderDeleteFixture(t)
	require.NoError(t, fixture.service.Delete(fixture.session, &fixture.personal, "Test"))

	// Deleting the last Folder fails, and leaves it in place
	err := fixture.service.Delete(fixture.session, &fixture.news, "Test")
	require.Error(t, err)

	remaining := model.NewFolder()
	require.NoError(t, fixture.service.LoadByID(fixture.session, fixture.userID, fixture.news.FolderID, &remaining))
}

// TestFolderDeleteByUserID deletes every Folder when the account itself goes
func TestFolderDeleteByUserID(t *testing.T) {

	fixture := newFolderDeleteFixture(t)
	fixture.saveFollowing(t, fixture.personal)

	// Account deletion removes the last Folder too, and never moves follows around
	require.NoError(t, fixture.service.DeleteByUserID(fixture.session, fixture.userID, "Test"))

	count, err := fixture.service.Count(fixture.session, exp.Equal("userId", fixture.userID))
	require.NoError(t, err)
	require.Zero(t, count)
}
