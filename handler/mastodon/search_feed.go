package mastodon

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/toot/object"
)

// feedSearchScan is the most posts in the User's feed that one search reads, newest arrivals first
const feedSearchScan = 5000

// feedSearchBatch is how many of those posts are looked up in the cache at once
const feedSearchBatch = 200

// searchFeed finds posts in the User's own feed that match the query. Only posts whose
// text is still in the cache can be found, which is usually those from the last few days.
func searchFeed(ctx context.Context, factory *service.Factory, session data.Session, auth model.Authorization, parsed searchQuery) ([]model.NewsItem, error) {

	const location = "handler.mastodon.searchFeed"

	// RULE: An anonymous caller has no feed
	if auth.NotAuthenticated() || parsed.isEmpty() {
		return []model.NewsItem{}, nil
	}

	// The cache keeps a post by when it arrived, not by when it was written
	newsItems, err := factory.NewsFeed().QueryByUserID(session, auth.UserID, exp.And(), option.SortDesc("createDate"), option.MaxRows(feedSearchScan))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying feed")
	}

	// Compare the text of each post that is still in the cache
	result := make([]model.NewsItem, 0)
	authors := make([]model.PersonLink, 0)

	for batch := range slices.Chunk(newsItems, feedSearchBatch) {

		urls := make([]string, len(batch))

		for index := range batch {
			urls[index] = batch[index].URL
		}

		documents, err := factory.ActivityStream().QueryByURLs(ctx, auth.UserID, urls)

		if err != nil {
			return nil, derp.Wrap(err, location, "Reading cached posts")
		}

		for index := range batch {
			if document, found := documents[batch[index].URL]; found && parsed.matches(postText(document)) && parsed.fits(documentFacts(document, batch[index])) {
				result = append(result, batch[index])
				authors = append(authors, model.PersonLink{ProfileURL: documentAuthorURL(document)})
			}
		}
	}

	// RULE: Posts by people the caller blocks are left out
	return withoutBlockedAuthors(factory, session, auth, result, authors)
}

// withoutBlockedAuthors removes each NewsItem whose author, at the same position in authors, is blocked
func withoutBlockedAuthors(factory *service.Factory, session data.Session, auth model.Authorization, newsItems []model.NewsItem, authors []model.PersonLink) ([]model.NewsItem, error) {

	// RULE: withoutBlocked edits the list it is given, so it gets a copy
	allowed, err := withoutBlocked(factory, session, auth, slices.Clone(authors))

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.withoutBlockedAuthors", "Checking rules")
	}

	visible := make(map[string]bool, len(allowed))

	for _, author := range allowed {
		visible[author.ProfileURL] = true
	}

	result := make([]model.NewsItem, 0, len(newsItems))

	for index := range newsItems {
		if visible[authors[index].ProfileURL] {
			result = append(result, newsItems[index])
		}
	}

	return result, nil
}

// feedStatuses builds the Status for each NewsItem, in order, leaving out any that is not ready when the
// context ends
func feedStatuses(ctx context.Context, factory *service.Factory, auth model.Authorization, newsItems []model.NewsItem) []object.Status {

	statuses := make([]*object.Status, len(newsItems))

	var waitGroup sync.WaitGroup

	// Each one is built alone, so that one slow server costs only its own post
	for index := range newsItems {

		waitGroup.Add(1)

		go func() {
			defer recoverGoroutine("handler.mastodon.feedStatuses")
			defer waitGroup.Done()

			if status, found := resolveWithin(ctx, factory, func(session data.Session) (object.Status, bool) {
				posts := newsItemsToPosts(factory, session, auth, newsItems[index:index+1])
				return posts[0], posts[0].URI != ""
			}); found {
				statuses[index] = &status
			}
		}()
	}

	waitGroup.Wait()

	result := make([]object.Status, 0, len(statuses))

	for _, status := range statuses {
		if status != nil {
			result = append(result, *status)
		}
	}

	return result
}

// documentFacts returns what filters check about a post in the feed
func documentFacts(document streams.Document, newsItem model.NewsItem) postFacts {

	facts := postFacts{
		author:   documentAuthorURL(document),
		date:     newsItemDate(newsItem),
		language: documentLanguage(document),
		poll:     document.Type() == vocab.ActivityTypeQuestion,
		link:     hasWebLink(document.Content()),
		reply:    document.InReplyTo().ID() != "",

		// RULE: An article's summary is its teaser, not a content warning
		sensitive: document.Get("sensitive").Bool() || (document.Summary() != "" && !isRemoteArticle(document)),
	}

	for _, media := range mapDocumentToMediaAttachments(document) {
		facts.media = append(facts.media, media.Type)
	}

	return facts
}

// newsItemDate returns when a post in the feed was published, or when it arrived if it does not say
func newsItemDate(newsItem model.NewsItem) time.Time {

	if newsItem.PublishDate > 0 {
		return time.Unix(newsItem.PublishDate, 0).UTC()
	}

	return time.UnixMilli(newsItem.CreateDate).UTC()
}

// postText returns the words of a post: its title, content warning and body
func postText(document streams.Document) string {
	return plainText(document.Name() + " <p>" + document.Summary() + " <p>" + document.Content())
}
