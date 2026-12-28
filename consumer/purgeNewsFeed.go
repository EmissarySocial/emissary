package consumer

import (
	"context"
	"time"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/rs/zerolog/log"
)

// newsFeedRetention is how long a NewsItem is kept after it arrives, read or unread.  It must
// outlast service.NewsItemPollHorizon, or a purged post that is still in its source comes back.
const newsFeedRetention = 180 * 24 * time.Hour

// purgeNewsFeedTimeout bounds one Domain's purge, which deletes from the whole NewsFeed collection
const purgeNewsFeedTimeout = 15 * time.Minute

// PurgeNewsFeed permanently removes every NewsItem on a Domain that arrived more than
// newsFeedRetention ago
func PurgeNewsFeed(factory *service.Factory, _ mapof.Any) queue.Result {

	const location = "consumer.PurgeNewsFeed"

	log.Trace().Str("host", factory.Hostname()).Msg("Task: PurgeNewsFeed")

	// RULE: No transaction.  The first run can outlast MongoDB's 60-second limit, and a repeated
	// or partial run is harmless, because each delete is by date.
	ctx, cancel := context.WithTimeout(context.Background(), purgeNewsFeedTimeout)
	defer cancel()

	session, err := factory.Server().Session(ctx)

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Opening database session", factory.Hostname()))
	}

	defer session.Close()

	// journal.createDate is stored in Unix MILLISECONDS
	cutoffMillis := time.Now().Add(-newsFeedRetention).UnixMilli()

	users, err := factory.User().RangeAll(session)

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Listing Users", factory.Hostname()))
	}

	// RULE: Report and continue, so that one User who fails every run does not starve the rest
	errorCount := 0

	for user := range users {
		if err := factory.NewsFeed().PurgeByUserID(session, user.UserID, cutoffMillis); err != nil {
			derp.Report(derp.Wrap(err, location, "Purging NewsFeed", user.UserID))
			errorCount = errorCount + 1
		}
	}

	// Surface a failure now, so the task is retried
	if errorCount > 0 {
		return queue.Error(derp.Internal(location, "Unable to purge the NewsFeed of one or more Users", errorCount))
	}

	// Yesterday's news
	return queue.Success()
}
