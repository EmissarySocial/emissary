package consumer

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
)

// PollFollowing_Feed fetches one feed when it is due, and then queues the poll of each of its
// followers, which reads the copy that this task stored
func PollFollowing_Feed(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {

	const location = "consumer.PollFollowing_Feed"

	// RULE: A feed task names its feed
	feedURL := args.GetString("url")

	if feedURL == "" {
		return queue.Failure(derp.BadRequest(location, "Feed URL is required"))
	}

	// Fetch the feed once, for every follower
	_, fetchError := factory.FeedReader().Refresh(feedURL)

	// RULE: A 429 rate-limits the whole HOST, so the task waits and no Following is touched
	if isTooMany, _ := derp.IsTooManyRequests(fetchError); isTooMany {
		return requeue(derp.Wrap(fetchError, location, "Fetching feed", feedURL))
	}

	// Find the followers of this feed that are due
	followingService := factory.Following()
	followings, err := followingService.RangePollableFeed(session, feedURL)

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Listing pollable Following records", feedURL))
	}

	// A feed that was read, or an address that is not a feed, is polled by each follower's own task
	if fetchError == nil {
		for following := range followings {
			publishPollFollowing(factory, session, &following)
		}

		// Extra! Extra! Read all about it!
		return queue.Success()
	}

	// RULE: A failed fetch is recorded on every follower here, so that each one does not fetch the feed again
	for following := range followings {
		if err := followingService.SetStatusPollError(session, &following, fetchError); err != nil {
			return queue.Error(derp.Wrap(err, location, "Recording failed poll", "following: "+following.URL))
		}
	}

	// Report only what nothing here can account for, once for the feed (BUG-148)
	if shouldReportPollError(fetchError) {
		derp.Report(derp.Wrap(fetchError, location, "Fetching feed", feedURL))
	}

	// No news is bad news
	return queue.Success()
}
