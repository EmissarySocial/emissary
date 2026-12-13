package service

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestFollowingMoveByFolder_Scope moves only this User's live follows in the named Folder
func TestFollowingMoveByFolder_Scope(t *testing.T) {

	fixture := newFolderDeleteFixture(t)
	followingService := fixture.service.followingService

	// One follow to move, and three that must stay where they are
	moving := fixture.saveFollowing(t, fixture.personal)
	otherFolder := fixture.saveFollowing(t, fixture.news)
	deleted := fixture.saveFollowing(t, fixture.personal)
	require.NoError(t, fixture.session.Collection("Following").Delete(&deleted, "Fixture"))

	otherUser := fixture.saveFollowing(t, fixture.personal)
	otherUser.UserID = primitive.NewObjectID()
	require.NoError(t, fixture.session.Collection("Following").Save(&otherUser, "Fixture"))

	// Move everything from Personal into News
	require.NoError(t, followingService.MoveByFolder(fixture.session, fixture.userID, fixture.personal.FolderID, &fixture.news))

	// Only the live follow of this User in Personal moved
	require.Equal(t, fixture.news.FolderID, fixture.loadFollowing(t, moving.FollowingID).FolderID.Value())
	require.Equal(t, fixture.news.FolderID, fixture.loadFollowing(t, otherFolder.FollowingID).FolderID.Value())
	require.Equal(t, fixture.personal.FolderID, fixture.loadFollowing(t, otherUser.FollowingID).FolderID.Value())

	deletedFollowing := fixture.loadFollowing(t, deleted.FollowingID)
	require.NotZero(t, deletedFollowing.DeleteDate)
	require.Equal(t, fixture.personal.FolderID, deletedFollowing.FolderID.Value())

	// Open pages were told that the follows moved
	fixture.requireFollowingUpdated(t)
}

// TestFollowingMoveByFolder_Empty succeeds when the Folder holds no follows
func TestFollowingMoveByFolder_Empty(t *testing.T) {

	fixture := newFolderDeleteFixture(t)
	followingService := fixture.service.followingService

	require.NoError(t, followingService.MoveByFolder(fixture.session, fixture.userID, fixture.personal.FolderID, &fixture.news))
	fixture.requireFollowingUpdated(t)
}
