package model

import (
	"github.com/benpate/rosetta/sliceof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// FolderList contains a group of folders and the currently selected folder.
// This is used by the Inbox templates to display all folders for a User.
type FolderList struct {
	Folders                sliceof.Object[Folder] `json:"folders"`
	Section                string                 `json:"section"`
	SelectedID             primitive.ObjectID     `json:"selectedId"`
	HasUnreadNotifications bool                   `json:"hasUnreadNotifications"` // TRUE if any unread notifications exist (for the pinned sidebar dot)
	UserIsPublic           bool                   `json:"userIsPublic"`           // TRUE if the User's profile is public (a hidden one cannot follow people)
}

// NewFolderList returns a fully initialized FolderList object
func NewFolderList() FolderList {
	return FolderList{
		Folders: sliceof.NewObject[Folder](),
	}
}

// LoadingCount returns how many Followings in a Folder are loading their first posts.
// The zero ID is "My Inbox", which counts every Folder.
func (list FolderList) LoadingCount(folderID primitive.ObjectID) int {

	total := 0

	for _, folder := range list.Folders {

		// RULE: "My Inbox" counts every Folder, and any other ID counts only its own
		if folderID.IsZero() || (folder.FolderID == folderID) {
			total += folder.LoadingCount
		}
	}

	return total
}

// IsLoading returns TRUE if any Following in a Folder is loading its first posts
func (list FolderList) IsLoading(folderID primitive.ObjectID) bool {

	for _, folder := range list.Folders {

		// RULE: "My Inbox" checks every Folder, and any other ID checks only its own
		if !folderID.IsZero() && (folder.FolderID != folderID) {
			continue
		}

		if folder.LoadingCount > 0 {
			return true
		}
	}

	return false
}

// Selected returns the currently selected folder
func (list FolderList) Selected() Folder {

	// Try to find the folder in the available list
	if !list.SelectedID.IsZero() {
		for _, folder := range list.Folders {
			if folder.FolderID == list.SelectedID {
				return folder
			}
		}
	}

	// Otherwise, make a synthetic "My Inbox" result, the view of every folder at once.
	all := NewFolder()
	all.FolderID = primitive.NilObjectID
	all.Label = "My Inbox"
	all.Icon = "inbox"
	all.Layout = "SOCIAL"
	return all
}

// HasSelection returns TRUE if a folder is currently selected
func (list FolderList) HasSelection() bool {
	return list.SelectedID != primitive.NilObjectID
}

// ByID scans the list for the folder with the specified ID
func (list FolderList) ByID(folderID primitive.ObjectID) Folder {
	for _, folder := range list.Folders {
		if folder.FolderID == folderID {
			return folder
		}
	}

	return NewFolder()
}
