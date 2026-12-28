package service

import (
	"context"
	"slices"
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/convert"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// librarySearchScan is the most bookmarks, likes, or mentions that one search reads of each, newest first
const librarySearchScan = 1000

// mentionTypes are the Notifications about a post that names the User
var mentionTypes = []string{model.NotificationTypeMention, model.NotificationTypeReply, model.NotificationTypeQuote, model.NotificationTypeDirect}

// LibraryPost is a post from another server that a User bookmarked, liked, or was mentioned in
type LibraryPost struct {
	URL       string           // Address that the post was saved under
	Document  streams.Document // Copy of the post, from the User's inbox or the cache
	IsMention bool             // TRUE if the copy came from the User's inbox, which its own server may no longer share
}

// SearchLibrary finds the posts that the User bookmarked, liked, or was mentioned in, that match the query: those on
// this server, checked only for their words, and those on others, found only while in the cache or the User's inbox.
func (service *User) SearchLibrary(ctx context.Context, session data.Session, authorization model.Authorization, query model.TextQuery) ([]model.Stream, []LibraryPost, error) {

	const location = "service.User.SearchLibrary"

	// RULE: An anonymous visitor has no library
	if authorization.NotAuthenticated() || query.IsEmpty() {
		return []model.Stream{}, []LibraryPost{}, nil
	}

	// Gather the posts that the User saved, and the ones that mention them
	saved, err := service.savedPostURLs(session, authorization.UserID)

	if err != nil {
		return nil, nil, derp.Wrap(err, location, "Listing bookmarks and likes")
	}

	mentions, err := service.mentionDocuments(session, authorization.UserID)

	if err != nil {
		return nil, nil, derp.Wrap(err, location, "Reading mentions")
	}

	// Posts on this server are read from the database, and any others from the cache
	local := make([]model.Stream, 0)
	remote := make([]string, 0, len(saved))

	for _, url := range saved {

		if !strings.HasPrefix(url, service.host+"/") {
			remote = append(remote, url)
			continue
		}

		// RULE: A saved post is found only while the User may still view it
		stream := model.NewStream()

		if err := service.streamService.LoadVisibleByURL(session, &authorization, url, &stream); err != nil {
			continue
		}

		if query.Matches(convert.StreamText(&stream)) {
			local = append(local, stream)
		}
	}

	// Read the others from the cache, where a post stays for only a few days
	cached, err := service.activityService.QueryByURLs(ctx, authorization.UserID, remote)

	if err != nil {
		return nil, nil, derp.Wrap(err, location, "Reading cached posts")
	}

	// RULE: The inbox copy of a mention is the one its author sent, so it comes first
	posts := make([]LibraryPost, 0, len(mentions)+len(cached))

	for url, document := range mentions {
		posts = append(posts, LibraryPost{URL: url, Document: document, IsMention: true})
	}

	for url, document := range cached {
		if _, exists := mentions[url]; !exists {
			posts = append(posts, LibraryPost{URL: url, Document: document})
		}
	}

	// Compare the text of each one
	posts = slices.DeleteFunc(posts, func(post LibraryPost) bool {
		return !query.Matches(convert.DocumentText(post.Document)) || !query.Fits(model.DocumentFacts(post.Document, post.Document.Published()))
	})

	// RULE: Posts by people the User blocks are left out
	authorURLs := make([]string, len(posts))

	for index := range posts {
		authorURLs[index] = model.DocumentAuthorURL(posts[index].Document)
	}

	blocked, err := service.ruleService.BlockedProfiles(session, authorization.UserID, authorURLs)

	if err != nil {
		return nil, nil, derp.Wrap(err, location, "Checking rules")
	}

	// Check it out
	return local, slices.DeleteFunc(posts, func(post LibraryPost) bool {
		return blocked[model.DocumentAuthorURL(post.Document)]
	}), nil
}

// savedPostURLs lists the URLs of the User's newest bookmarked and liked posts, each once
func (service *User) savedPostURLs(session data.Session, userID primitive.ObjectID) ([]string, error) {

	const location = "service.User.savedPostURLs"

	// Read the newest bookmarks and likes
	bookmarks, err := service.bookmarkService.QueryByUser(session, userID, exp.All(), option.SortDesc("createDate"), option.MaxRows(librarySearchScan))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying bookmarks")
	}

	likes, err := service.responseService.Query(session, exp.Equal("userId", userID).AndEqual("type", vocab.ActivityTypeLike), option.SortDesc("createDate"), option.MaxRows(librarySearchScan))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying likes")
	}

	// Combine them, listing a post that is both bookmarked and liked once
	result := make([]string, 0, len(bookmarks)+len(likes))

	for _, bookmark := range bookmarks {
		result = append(result, bookmark.URL)
	}

	for _, like := range likes {
		result = append(result, like.Object)
	}

	// Love it or list it
	slices.Sort(result)
	return slices.Compact(result), nil
}

// mentionDocuments returns the posts that mention the User, as their authors sent them, keyed by URL
func (service *User) mentionDocuments(session data.Session, userID primitive.ObjectID) (map[string]streams.Document, error) {

	const location = "service.User.mentionDocuments"

	// Read the newest notifications about mentions
	notifications, err := service.notificationService.QueryByUserID(session, userID, exp.In("type", mentionTypes), option.SortDesc("createDate"), option.MaxRows(librarySearchScan))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying notifications")
	}

	// Collect the activity behind each one
	activityIDs := make([]string, 0, len(notifications))

	for _, notification := range notifications {
		if notification.ActivityID != "" {
			activityIDs = append(activityIDs, notification.ActivityID)
		}
	}

	result := make(map[string]streams.Document, len(activityIDs))

	if len(activityIDs) == 0 {
		return result, nil
	}

	// RULE: Only this User's own inbox is read
	rows, err := service.inboxService.Query(session, exp.Equal("userId", userID).AndIn("activityId", activityIDs), option.SortDesc("_id"))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying inbox")
	}

	// RULE: A message counts only from its own author, on the server its address names
	client := service.activityService.UserClient(userID)

	for _, document := range LatestMessages(rows, client) {
		result[document.ID()] = document
	}

	// You've got mail
	return result, nil
}
