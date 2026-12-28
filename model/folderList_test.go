package model

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestFolderList_LoadingCount confirms a Folder reports its own count, and "My Inbox" the sum of every Folder
func TestFolderList_LoadingCount(t *testing.T) {

	feeds := NewFolder()
	feeds.LoadingCount = 2

	videos := NewFolder()
	videos.LoadingCount = 1

	quiet := NewFolder()

	list := NewFolderList()
	list.Folders = append(list.Folders, feeds, videos, quiet)

	require.Equal(t, 2, list.LoadingCount(feeds.FolderID))
	require.Equal(t, 0, list.LoadingCount(quiet.FolderID))
	require.Equal(t, 3, list.LoadingCount(primitive.NilObjectID), "My Inbox counts every Folder")
	require.Equal(t, 0, list.LoadingCount(primitive.NewObjectID()), "a Folder that is not listed counts nothing")

	require.True(t, list.IsLoading(videos.FolderID))
	require.False(t, list.IsLoading(quiet.FolderID))
	require.True(t, feeds.IsLoading())
	require.False(t, quiet.IsLoading())
}

// TestFolder_LoadingCountNeverExported confirms an export carries no loading count, which an import would trust
func TestFolder_LoadingCountNeverExported(t *testing.T) {

	folder := NewFolder()
	folder.LoadingCount = 4

	exported, err := json.Marshal(folder)
	require.NoError(t, err)
	require.NotContains(t, string(exported), "loadingCount")
}
