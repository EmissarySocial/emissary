package service

import (
	"context"
	"slices"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/convert"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// newsFeedSearchScan is the most posts in the User's feed that one search reads, newest arrivals first
const newsFeedSearchScan = 5000

// newsFeedSearchBatch is how many of those posts are looked up in the cache at once
const newsFeedSearchBatch = 200

// Search finds posts in the User's own feed that match the query. Only posts whose
// text is still in the cache can be found, which is usually those from the last few days.
func (service *NewsFeed) Search(ctx context.Context, session data.Session, userID primitive.ObjectID, query model.TextQuery) ([]model.NewsItem, error) {

	const location = "service.NewsFeed.Search"

	// RULE: An anonymous caller has no feed
	if userID.IsZero() || query.IsEmpty() {
		return []model.NewsItem{}, nil
	}

	// The cache keeps a post by when it arrived, not by when it was written
	newsItems, err := service.QueryByUserID(session, userID, exp.And(), option.SortDesc("createDate"), option.MaxRows(newsFeedSearchScan))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying feed")
	}

	// Compare the text of each post that is still in the cache
	matches := make([]model.NewsItem, 0)
	authorURLs := make([]string, 0)

	for batch := range slices.Chunk(newsItems, newsFeedSearchBatch) {

		// Read this batch of posts from the cache
		urls := make([]string, len(batch))

		for index := range batch {
			urls[index] = batch[index].URL
		}

		documents, err := service.activityStreamService.QueryByURLs(ctx, userID, urls)

		if err != nil {
			return nil, derp.Wrap(err, location, "Reading cached posts")
		}

		for index := range batch {
			if document, found := documents[batch[index].URL]; found && query.Matches(convert.DocumentText(document)) && query.Fits(model.DocumentFacts(document, newsItemDate(batch[index]))) {
				matches = append(matches, batch[index])
				authorURLs = append(authorURLs, model.DocumentAuthorURL(document))
			}
		}
	}

	// RULE: Posts by people the User blocks are left out
	blocked, err := service.ruleService.BlockedProfiles(session, userID, authorURLs)

	if err != nil {
		return nil, derp.Wrap(err, location, "Checking rules")
	}

	result := make([]model.NewsItem, 0, len(matches))

	for index := range matches {
		if !blocked[authorURLs[index]] {
			result = append(result, matches[index])
		}
	}

	// Good news, everyone!
	return result, nil
}

// newsItemDate returns when a post in the feed was published, or when it arrived if it does not say
func newsItemDate(newsItem model.NewsItem) time.Time {

	if newsItem.PublishDate > 0 {
		return time.Unix(newsItem.PublishDate, 0).UTC()
	}

	return time.UnixMilli(newsItem.CreateDate).UTC()
}
