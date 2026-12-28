package model

import (
	"github.com/benpate/data/journal"
	"github.com/benpate/form"
	"github.com/benpate/toot/object"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Folder represents a custom folder that organizes incoming messages
type Folder struct {
	FolderID     primitive.ObjectID `json:"folderId"    bson:"_id"`          // Unique ID for this folder
	UserID       primitive.ObjectID `json:"userId"      bson:"userId"`       // ID of the User who owns this folder
	Label        string             `json:"label"       bson:"label"`        // Label of the folder
	Icon         string             `json:"icon"        bson:"icon"`         // Icon of the folder
	Layout       string             `json:"layout"      bson:"layout"`       // Layout type of the folder
	Group        int                `json:"group"       bson:"group"`        // Group number of the folder (starting with 1)
	Rank         int                `json:"rank"        bson:"rank"`         // Sort order of the folder
	UnreadCount  int                `json:"unreadCount" bson:"unreadCount"`  // Number of unread messages in this folder
	LoadingCount int                `json:"-"           bson:"loadingCount"` // Number of Followings in this folder that are loading their first posts

	journal.Journal `json:"-" bson:",inline"`
}

// NewFolder returns a fully initialized Folder object
func NewFolder() Folder {
	return Folder{
		FolderID: primitive.NewObjectID(),
		Icon:     "folder",
		Label:    "New Folder",
		Layout:   "SOCIAL",
	}
}

/******************************************
 * data.Object Interface
 ******************************************/

// ID returns the primary key of this Folder, as a string
func (folder Folder) ID() string {
	return folder.FolderID.Hex()
}

/******************************************
 * Other Data Accessors
 ******************************************/

// IsLoading returns TRUE if any Following in this Folder is loading its first posts
func (folder Folder) IsLoading() bool {
	return folder.LoadingCount > 0
}

// LookupCode returns this Folder as a form.LookupCode, so it can be listed in a picker
func (folder Folder) LookupCode() form.LookupCode {
	return form.LookupCode{
		Value: folder.FolderID.Hex(),
		Label: folder.Label,
	}
}

/******************************************
 * AccessLister Interface
 ******************************************/

// State returns the current state of this Folder.
// It is part of the AccessLister interface
func (folder *Folder) State() string {
	return "default"
}

// IsAuthor returns TRUE if the provided UserID the author of this Folder
// It is part of the AccessLister interface
func (folder *Folder) IsAuthor(authorID primitive.ObjectID) bool {
	return false
}

// IsMyself returns TRUE if this object directly represents the provided UserID
// It is part of the AccessLister interface
func (folder *Folder) IsMyself(userID primitive.ObjectID) bool {
	return !userID.IsZero() && userID == folder.UserID
}

// RolesToGroupIDs returns a slice of Group IDs that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (folder *Folder) RolesToGroupIDs(roleIDs ...string) Permissions {
	return defaultRolesToGroupIDs(folder.UserID, roleIDs...)
}

// RolesToPrivilegeIDs returns a slice of Privilege IDs that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (folder *Folder) RolesToPrivilegeIDs(roleIDs ...string) Permissions {
	return NewPermissions()
}

/******************************************
 * Mastodon API
 ******************************************/

// Toot returns this Folder as its Mastodon API equivalent
func (folder Folder) Toot() object.List {
	return object.List{
		ID:            folder.FolderID.Hex(),
		Title:         folder.Label,
		RepliesPolicy: object.ListRepliesPolicyFollowed,
	}
}

// GetRank returns the sort rank of this Folder
func (folder Folder) GetRank() int64 {
	return int64(folder.Rank)
}
