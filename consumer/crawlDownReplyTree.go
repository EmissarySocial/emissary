package consumer

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
)

// CrawlDownReplyTree loads the replies below an ActivityStream document into the cache, a few at a
// time, and requeues itself until it has loaded them all or reached the limits in crawlThread.go
func CrawlDownReplyTree(factory *service.Factory, args mapof.Any) queue.Result {

	const location = "consumer.CrawlDownReplyTree"

	// RULE: A task stored by an older version may carry a depth, and one at the cap stops before any I/O
	if args.GetInt("depth") >= maxCrawlDepth {
		return queue.Success()
	}

	// Get an ActivityStreams client for the whole application
	client := factory.ActivityStream().AppClient()

	// RULE: A task that does not own a crawl loads its one reply and follows nothing. Older versions
	// stored one such task for each reply, so a crawl started by each would multiply without limit.
	if !ownsReplyCrawl(args) {

		if _, err := client.Load(args.GetString("url")); err != nil {
			return requeue(derp.Wrap(err, location, "Loading document"))
		}

		return queue.Success()
	}

	// Load replies until this run's time is up
	crawl := newReplyCrawl(client, args)
	delay, isFinished := crawl.run()

	if isFinished {
		return queue.Success()
	}

	// RULE: The rest of the crawl travels in this task's own arguments. The queue stores the same map
	// when it runs the task again, so one task holds the whole crawl, whichever server runs it.
	crawl.writeArgs(args)
	return queue.Requeue(delay)
}
