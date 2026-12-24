package mastodon

import (
	"context"
	"slices"
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/convert"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/toot/object"
)

// librarySearchScan is the most bookmarks, likes, or mentions that one search reads of each, newest first
const librarySearchScan = 1000

// mentionTypes are the Notifications about a post that names the User
var mentionTypes = []string{model.NotificationTypeMention, model.NotificationTypeReply, model.NotificationTypeQuote, model.NotificationTypeDirect}

// searchLibrary finds the posts that the User bookmarked, liked, or was mentioned in, that match the
// query. A post on another server can be found only while its text is in the cache or the User's inbox.
func searchLibrary(ctx context.Context, factory *service.Factory, session data.Session, auth model.Authorization, parsed model.TextQuery) ([]foundStatus, error) {

	const location = "handler.mastodon.searchLibrary"

	// RULE: An anonymous caller has no library
	if auth.NotAuthenticated() || parsed.IsEmpty() {
		return []foundStatus{}, nil
	}

	// Gather the posts that the User saved, and the ones that mention them
	saved, err := savedPostURLs(factory, session, auth)

	if err != nil {
		return nil, derp.Wrap(err, location, "Listing bookmarks and likes")
	}

	documents, err := mentionDocuments(factory, session, auth)

	if err != nil {
		return nil, derp.Wrap(err, location, "Reading mentions")
	}

	// Remember which ones came from the inbox, since another server may no longer share them
	mentioned := make(map[string]bool, len(documents))

	for url := range documents {
		mentioned[url] = true
	}

	// Posts on this server are read from the database, and any others from the cache
	result := make([]foundStatus, 0)
	remote := make([]string, 0, len(saved))

	for _, url := range saved {

		if !strings.HasPrefix(url, factory.Host()+"/") {
			remote = append(remote, url)
			continue
		}

		if found, ok := searchLibraryStream(factory, session, auth, parsed, url); ok {
			result = append(result, found)
		}
	}

	// Read the others from the cache, where a post stays for only a few days
	cached, err := factory.ActivityStream().QueryByURLs(ctx, auth.UserID, remote)

	if err != nil {
		return nil, derp.Wrap(err, location, "Reading cached posts")
	}

	// RULE: The inbox copy of a mention is the one its author sent, so it comes first
	for url, document := range cached {
		if _, exists := documents[url]; !exists {
			documents[url] = document
		}
	}

	// Compare the text of each one
	matches := make([]foundStatus, 0)
	authors := make([]model.PersonLink, 0)

	for url, document := range documents {

		if !parsed.Matches(convert.DocumentText(document)) || !parsed.Fits(model.DocumentFacts(document, document.Published())) {
			continue
		}

		matches = append(matches, foundStatus{
			url:  url,
			date: document.Published().Unix(),
			build: func(session data.Session) (object.Status, bool) {

				if status, err := statusForBookmarkURL(factory, session, auth, url); err == nil {
					return status, true
				}

				// A mention can always be built from the copy in the inbox
				if mentioned[url] {
					return inboxDocumentStatus(factory, session, auth, document), true
				}

				return object.Status{}, false
			},
		})

		authors = append(authors, model.PersonLink{ProfileURL: model.DocumentAuthorURL(document)})
	}

	// RULE: Posts by people the caller blocks are left out
	matches, err = withoutBlockedAuthors(factory, session, auth, matches, authors)

	if err != nil {
		return nil, derp.Wrap(err, location, "Checking rules")
	}

	// Check it out
	return append(result, matches...), nil
}

// searchLibraryStream returns a local post that the User saved, if they may still view it and it matches
func searchLibraryStream(factory *service.Factory, session data.Session, auth model.Authorization, parsed model.TextQuery, url string) (foundStatus, bool) {

	stream := model.NewStream()

	if err := factory.Stream().LoadByURL(session, url, &stream); err != nil {
		return foundStatus{}, false
	}

	if err := userCanStream(factory, session, &auth, &stream, "view"); err != nil {
		return foundStatus{}, false
	}

	if !parsed.Matches(streamText(&stream)) {
		return foundStatus{}, false
	}

	status := tootStream(factory, session, &stream)
	return foundStatus{url: stream.URL, date: stream.DisplayDate(), status: status}, parsed.Fits(statusFacts(status))
}

// inboxDocumentStatus builds the Status of a post from the copy of it in the User's inbox
func inboxDocumentStatus(factory *service.Factory, session data.Session, auth model.Authorization, document streams.Document) object.Status {

	client := factory.ActivityStream().UserClient(auth.UserID)
	status := documentToStatus(document, accountForActor(client, factory, session, auth, model.DocumentAuthorURL(document), newAccountMemo()))

	applyRemoteReply(&status, client, factory, session, document)
	applyLinkCard(factory, session, &status)
	return status
}

// savedPostURLs lists the URLs of the User's newest bookmarked and liked posts, each once
func savedPostURLs(factory *service.Factory, session data.Session, auth model.Authorization) ([]string, error) {

	const location = "handler.mastodon.savedPostURLs"

	// Read the newest bookmarks and likes
	bookmarks, err := factory.Bookmark().QueryByUser(session, auth.UserID, exp.All(), option.SortDesc("createDate"), option.MaxRows(librarySearchScan))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying bookmarks")
	}

	likes, err := factory.Response().Query(session, exp.Equal("userId", auth.UserID).AndEqual("type", vocab.ActivityTypeLike), option.SortDesc("createDate"), option.MaxRows(librarySearchScan))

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
func mentionDocuments(factory *service.Factory, session data.Session, auth model.Authorization) (map[string]streams.Document, error) {

	const location = "handler.mastodon.mentionDocuments"

	// Read the newest notifications about mentions
	notifications, err := factory.Notification().QueryByUserID(session, auth.UserID, exp.In("type", mentionTypes), option.SortDesc("createDate"), option.MaxRows(librarySearchScan))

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
	rows, err := factory.Inbox().Query(session, exp.Equal("userId", auth.UserID).AndIn("activityId", activityIDs), option.SortDesc("_id"))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying inbox")
	}

	// RULE: A message counts only from its own author, on the server its address names
	client := factory.ActivityStream().UserClient(auth.UserID)

	for _, document := range latestDirectMessages(rows, client) {
		result[document.ID()] = document
	}

	// You've got mail
	return result, nil
}
