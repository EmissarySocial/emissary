package service

import (
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// folderStatusBuilder is the smallest dot that the inbox's folder-status renders against
type folderStatusBuilder struct {
	folders model.FolderList
	shown   string
}

// FoldersWithSelection returns the simulated Folder list
func (builder folderStatusBuilder) FoldersWithSelection(_ string) model.FolderList {
	return builder.folders
}

// QueryParam returns the simulated ?loading=
func (builder folderStatusBuilder) QueryParam(name string) string {
	if name == "loading" {
		return builder.shown
	}
	return ""
}

// newFolderStatusBuilder returns a dot whose open Folder has the given number of loading Followings
func newFolderStatusBuilder(loading int, shown string) folderStatusBuilder {

	folder := model.NewFolder()
	folder.LoadingCount = loading

	folders := model.NewFolderList()
	folders.Folders = append(folders.Folders, folder)
	folders.SelectedID = folder.FolderID

	return folderStatusBuilder{folders: folders, shown: shown}
}

// TestInboxFolderStatus_Loading confirms the note counts the loading Followings and polls with that count
func TestInboxFolderStatus_Loading(t *testing.T) {

	html := renderInboxTemplate(t, "folder-status", newFolderStatusBuilder(3, ""))

	require.Contains(t, html, "Loading posts from 3 new sources")
	require.Contains(t, html, "&loading=3")
	require.Contains(t, html, `hx-trigger="load delay:4s"`)
	require.NotContains(t, html, "refreshPage")
}

// TestInboxFolderStatus_OneSource confirms the note uses the singular for one Following
func TestInboxFolderStatus_OneSource(t *testing.T) {
	html := renderInboxTemplate(t, "folder-status", newFolderStatusBuilder(1, ""))
	require.Contains(t, html, "Loading posts from 1 new source.")
}

// TestInboxFolderStatus_CountChanged confirms a count that moves but has not reached zero only polls again
func TestInboxFolderStatus_CountChanged(t *testing.T) {

	html := renderInboxTemplate(t, "folder-status", newFolderStatusBuilder(2, "3"))

	require.Contains(t, html, "&loading=2")
	require.NotContains(t, html, "refreshPage")
}

// TestInboxFolderStatus_Finished confirms the page redraws its posts when the last Following finishes loading
func TestInboxFolderStatus_Finished(t *testing.T) {

	html := renderInboxTemplate(t, "folder-status", newFolderStatusBuilder(0, "1"))

	require.Contains(t, html, "refreshPage")
	require.NotContains(t, html, "Loading posts")
	require.NotContains(t, html, "hx-trigger")
}

// TestInboxFolderStatus_Quiet confirms a Folder that was not loading draws no note and sends nothing
func TestInboxFolderStatus_Quiet(t *testing.T) {

	for _, shown := range []string{"", "0"} {
		html := renderInboxTemplate(t, "folder-status", newFolderStatusBuilder(0, shown))
		require.NotContains(t, html, "Loading posts", "shown: %q", shown)
		require.NotContains(t, html, "refreshPage", "shown: %q", shown)
		require.NotContains(t, html, "hx-trigger", "a folder with nothing loading must not poll; shown: %q", shown)
	}
}

// linkPreviewBuilder is the smallest dot that the inbox's link-preview renders against
type linkPreviewBuilder struct {
	item    mapof.Any
	preview model.LinkPreview
}

// QueryParam returns the simulated ?id=
func (builder linkPreviewBuilder) QueryParam(name string) string {
	if name == "id" {
		return "https://news.example/feed#1"
	}
	return ""
}

// ActivityStream returns the simulated feed item
func (builder linkPreviewBuilder) ActivityStream(_ string) streams.Document {
	return streams.NewDocument(builder.item)
}

// FeedItemLinkPreview returns the simulated preview
func (builder linkPreviewBuilder) FeedItemLinkPreview(_ string) model.LinkPreview {
	return builder.preview
}

// TestInboxLinkPreview_Image confirms the page's picture is drawn, with its aspect ratio only when the page gave a size
func TestInboxLinkPreview_Image(t *testing.T) {

	preview := model.LinkPreview{
		Image:            "https://news.example/a.jpg",
		ImageWidth:       1200,
		ImageHeight:      630,
		ImageDescription: `A "quoted" picture`,
	}

	html := renderInboxTemplate(t, "link-preview", linkPreviewBuilder{preview: preview})
	require.Contains(t, html, `src="https://news.example/a.jpg"`)
	require.Contains(t, html, "aspect-ratio:1.9048")
	require.Contains(t, html, `alt="A &#34;quoted&#34; picture"`)

	preview.ImageHeight = 0
	unsized := renderInboxTemplate(t, "link-preview", linkPreviewBuilder{preview: preview})
	require.Contains(t, unsized, `src="https://news.example/a.jpg"`)
	require.NotContains(t, unsized, "aspect-ratio")
}

// TestInboxLinkPreview_Summary confirms the page's summary is drawn only for an item with no text of its own
func TestInboxLinkPreview_Summary(t *testing.T) {

	check := func(item mapof.Any, expected bool) {
		t.Helper()

		html := renderInboxTemplate(t, "link-preview", linkPreviewBuilder{
			item:    item,
			preview: model.LinkPreview{Description: "What the <article> says"},
		})

		require.NotContains(t, html, "<img", "item: %v", item)
		require.Equal(t, expected, strings.Contains(html, "What the &lt;article&gt; says"), "item: %v", item)
	}

	check(mapof.Any{"name": "Title only"}, true)
	check(mapof.Any{"content": "", "summary": ""}, true)
	check(mapof.Any{"content": "Its own text"}, false)
	check(mapof.Any{"summary": "Its own summary"}, false)
}

// TestInboxLinkPreview_Empty confirms a page with nothing to show draws nothing
func TestInboxLinkPreview_Empty(t *testing.T) {
	html := renderInboxTemplate(t, "link-preview", linkPreviewBuilder{})
	require.Empty(t, strings.TrimSpace(html))
}

// TestInboxFolderMenu_OpenFolderHasNoUnreadDot confirms the open folder, which is marked read as it opens, shows no dot
func TestInboxFolderMenu_OpenFolderHasNoUnreadDot(t *testing.T) {

	open := model.NewFolder()
	open.FolderID = primitive.NewObjectID()
	open.Label = "Open"
	open.UnreadCount = 4

	other := model.NewFolder()
	other.FolderID = primitive.NewObjectID()
	other.Label = "Other"
	other.UnreadCount = 2

	folders := model.NewFolderList()
	folders.Folders = append(folders.Folders, open, other)
	folders.SelectedID = open.FolderID

	html := renderInboxTemplate(t, "newsfeed-menu", folders)
	require.NotContains(t, html, "folder-unread-"+open.FolderID.Hex())
	require.Contains(t, html, "folder-unread-"+other.FolderID.Hex())
}

// TestInboxSidebar_MakesNoRequest confirms the sidebar is drawn only with its page
func TestInboxSidebar_MakesNoRequest(t *testing.T) {

	html := renderInboxTemplate(t, "newsfeed-sidebar", sidebarBuilder{folders: model.NewFolderList()})
	require.Contains(t, html, `id="app-sidebar"`)
	require.NotContains(t, html, "refreshSidebar")
	require.NotContains(t, html, "/@me/newsfeed/newsfeed-sidebar")
}

// sidebarBuilder is the smallest dot that the inbox's newsfeed-sidebar renders against
type sidebarBuilder struct {
	folders model.FolderList
}

// FoldersWithSelection returns the simulated Folder list
func (builder sidebarBuilder) FoldersWithSelection(_ string) model.FolderList {
	return builder.folders
}

// QueryParam returns no query string
func (builder sidebarBuilder) QueryParam(_ string) string {
	return ""
}
