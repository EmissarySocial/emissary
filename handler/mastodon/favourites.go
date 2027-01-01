package mastodon

import (
	"math"
	"strconv"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
)

// GetFavourites implements the Mastodon "get favourites" endpoint: the posts the caller has liked, newest first.
// https://docs.joinmastodon.org/methods/favourites/
func GetFavourites(serverFactory *server.Factory) func(model.Authorization, txn.GetFavourites) ([]object.Status, toot.PageInfo, error) {

	const location = "handler.mastodon_GetFavourites"

	return func(auth model.Authorization, t txn.GetFavourites) ([]object.Status, toot.PageInfo, error) {

		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Favourites are paged by their create date, which also serves as the cursor
		maxDate := int64(math.MaxInt64)

		if parsed, err := strconv.ParseInt(t.MaxID, 10, 64); err == nil {
			maxDate = parsed
		}

		limit := pageLimit(t.Limit)
		responses, err := factory.Response().QueryByUserAndDate(session, auth.UserID, vocab.ActivityTypeLike, maxDate, int(limit))

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Querying favourites")
		}

		// A Response only stores the post's URL, so look each one up in the news feed
		newsFeedService := factory.NewsFeed()
		newsItems := make([]model.NewsItem, 0, len(responses))
		missing := make([]string, 0)

		for _, response := range responses {

			newsItem := model.NewNewsItem()

			if err := newsFeedService.LoadByURL(session, auth.UserID, response.Object, &newsItem); err != nil {

				if derp.IsNotFound(err) {
					missing = append(missing, response.Object)
					continue
				}

				return nil, toot.PageInfo{}, derp.Wrap(err, location, "Loading message", response.Object)
			}

			newsItems = append(newsItems, newsItem)
		}

		// Collect the posts that are still in the feed
		statuses := make(map[string]object.Status, len(responses))

		for index, status := range newsItemsToPosts(factory, session, auth, newsItems) {
			statuses[newsItems[index].URL] = status
		}

		// RULE: The daily purge removes old NewsItems but keeps the likes, so load the other posts by their URLs
		for index, status := range statusesForURLs(factory, session, auth, missing) {
			if status != nil {
				status.Favourited = true
				statuses[missing[index]] = *status
			}
		}

		// List them in the order they were liked, without any post that cannot be loaded
		result := make([]object.Status, 0, len(statuses))

		for _, response := range responses {
			if status, exists := statuses[response.Object]; exists {
				result = append(result, status)
			}
		}

		// Paging cursors come from every favourite found, so ones with no post to show do not stall the client
		dates := make([]int64, len(responses))

		for index, response := range responses {
			dates[index] = response.CreateDate
		}

		pageInfo := datePageInfo(dates, limit)

		return result, pageInfo, nil
	}
}
