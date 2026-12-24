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
func searchFeed(ctx context.Context, factory *service.Factory, session data.Session, auth model.Authorization, parsed model.TextQuery) ([]model.NewsItem, error) {

	const location = "handler.mastodon.searchFeed"

	// RULE: An anonymous caller has no feed
	if auth.NotAuthenticated() || parsed.IsEmpty() {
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

		// Read this batch of posts from the cache
		urls := make([]string, len(batch))

		for index := range batch {
			urls[index] = batch[index].URL
		}

		documents, err := factory.ActivityStream().QueryByURLs(ctx, auth.UserID, urls)

		if err != nil {
			return nil, derp.Wrap(err, location, "Reading cached posts")
		}

		for index := range batch {
			if document, found := documents[batch[index].URL]; found && parsed.Matches(postText(document)) && parsed.Fits(documentFacts(document, newsItemDate(batch[index]))) {
				result = append(result, batch[index])
				authors = append(authors, model.PersonLink{ProfileURL: documentAuthorURL(document)})
			}
		}
	}

	// RULE: Posts by people the caller blocks are left out
	return withoutBlockedAuthors(factory, session, auth, result, authors)
}

// withoutBlockedAuthors removes each item whose author, at the same position in authors, is blocked
func withoutBlockedAuthors[T any](factory *service.Factory, session data.Session, auth model.Authorization, items []T, authors []model.PersonLink) ([]T, error) {

	// RULE: withoutBlocked edits the list it is given, so it gets a copy
	allowed, err := withoutBlocked(factory, session, auth, slices.Clone(authors))

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.withoutBlockedAuthors", "Checking rules")
	}

	visible := make(map[string]bool, len(allowed))

	for _, author := range allowed {
		visible[author.ProfileURL] = true
	}

	result := make([]T, 0, len(items))

	for index := range items {
		if visible[authors[index].ProfileURL] {
			result = append(result, items[index])
		}
	}

	return result, nil
}

// buildStatuses builds each post in order, leaving out any that is not ready when the context ends
func buildStatuses(ctx context.Context, factory *service.Factory, found []foundStatus) []object.Status {

	statuses := make([]*object.Status, len(found))

	var waitGroup sync.WaitGroup

	// Each one is built alone, so that one slow server costs only its own post
	for index := range found {

		if found[index].build == nil {
			statuses[index] = &found[index].status
			continue
		}

		waitGroup.Add(1)

		go func() {
			defer recoverGoroutine("handler.mastodon.buildStatuses")
			defer waitGroup.Done()

			if status, ready := resolveWithin(ctx, factory, found[index].build); ready {
				statuses[index] = &status
			}
		}()
	}

	// Wait for them all, then keep the ones that were ready, in order
	waitGroup.Wait()

	result := make([]object.Status, 0, len(statuses))

	for _, status := range statuses {
		if status != nil {
			result = append(result, *status)
		}
	}

	// Some assembly required
	return result
}

// documentFacts returns what filters check about a post from another server, published on the date given
func documentFacts(document streams.Document, date time.Time) model.PostFacts {

	facts := model.PostFacts{
		Author:   documentAuthorURL(document),
		Date:     date,
		Language: documentLanguage(document),
		Poll:     document.Type() == vocab.ActivityTypeQuestion,
		Link:     hasWebLink(document.Content()),
		Reply:    document.InReplyTo().ID() != "",

		// RULE: An article's summary is its teaser, not a content warning
		Sensitive: document.Get("sensitive").Bool() || (document.Summary() != "" && !isRemoteArticle(document)),
	}

	for _, media := range mapDocumentToMediaAttachments(document) {
		facts.Media = append(facts.Media, media.Type)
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
