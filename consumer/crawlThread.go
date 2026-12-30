package consumer

import (
	"slices"
	"time"

	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/collections"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/uri"
	"github.com/rs/zerolog/log"
)

// maxCrawlReplies is the most replies that one crawl of a thread will take, counting repeats
const maxCrawlReplies = 1000

// maxCrawlRepliesPerDocument is the most replies that a crawl will take from one document
const maxCrawlRepliesPerDocument = 500

// maxCrawlPauses is how many times one crawl may wait, for a rate limit or to retry failed replies
const maxCrawlPauses = 4

// maxCrawlPause is the longest that a crawl will wait for a host that is limiting requests
const maxCrawlPause = 1 * time.Hour

// crawlRetryDelay is how long a crawl waits before it tries its failed replies again
const crawlRetryDelay = 1 * time.Hour

// crawlRunTime is how long one run loads replies before it hands the rest back to the queue
const crawlRunTime = 10 * time.Second

// crawlCollectionTime is how long a run spends reading one document's collection of replies
const crawlCollectionTime = 2 * time.Minute

// maxCrawlURLLength is the longest reply URL that a crawl will store in its arguments
const maxCrawlURLLength = 2048

// ownsReplyCrawl returns TRUE if a task's arguments start a crawl, or carry one that is under way
func ownsReplyCrawl(args mapof.Any) bool {

	// CrawlUpReplyTree starts a crawl with "force"
	if args.GetBool("force") {
		return true
	}

	return len(args.GetSliceOfString("pending")) > 0
}

// replyCrawl is the state of one crawl, which is stored in its task's arguments between runs
type replyCrawl struct {
	client  streams.Client
	pending []string // URLs still to load, in order
	forced  int      // How many of the first pending URLs are followed even when already cached
	failed  []string // URLs that could not be loaded, to be tried again after a pause
	taken   int      // How many replies this crawl has taken so far, counting repeats
	pauses  int      // How many times this crawl has waited so far
}

// newReplyCrawl returns the crawl that a task's arguments describe
func newReplyCrawl(client streams.Client, args mapof.Any) replyCrawl {

	// A new crawl holds only the top of the thread, which the up-crawl has just cached
	if args.GetBool("force") {
		return replyCrawl{
			client:  client,
			pending: []string{args.GetString("url")},
			forced:  1,
		}
	}

	return replyCrawl{
		client:  client,
		pending: args.GetSliceOfString("pending"),
		forced:  args.GetInt("forced"),
		failed:  args.GetSliceOfString("failed"),
		taken:   args.GetInt("taken"),
		pauses:  args.GetInt("pauses"),
	}
}

// writeArgs stores this crawl in a task's arguments, in place of whatever started it
func (crawl *replyCrawl) writeArgs(args mapof.Any) {
	delete(args, "force")
	args["pending"] = crawl.pending
	args["forced"] = crawl.forced
	args["failed"] = crawl.failed
	args["taken"] = crawl.taken
	args["pauses"] = crawl.pauses
}

// run loads replies until the crawl is finished, must pause, or has used its time. It returns how
// long to wait before the next run, and TRUE if there is none.
func (crawl *replyCrawl) run() (time.Duration, bool) {

	const location = "consumer.replyCrawl.run"

	deadline := time.Now().Add(crawlRunTime)

	for len(crawl.pending) > 0 {

		url := crawl.pending[0]
		children, err := crawl.loadReplies(url, crawl.forced > 0)

		if err != nil {

			log.Debug().Str("location", location).Str("url", url).Int("code", derp.ErrorCode(err)).Msg("Reply could not be loaded")

			// A rate limit stops the whole crawl, because its other replies are often on the same host
			if isTooMany, retryAfter := derp.IsTooManyRequests(err); isTooMany && crawl.canPause(retryAfter) {
				crawl.pauses++
				crawl.forced = max(crawl.forced, 1) // The reply may be cached by now, and must still be followed
				return retryAfter, false
			}

			// RULE: A client error is final, which includes a rate limit too long to wait for
			if !derp.IsClientError(err) {
				crawl.failed = append(crawl.failed, url)
			}
		}

		// Move on to the next reply, with this one's own replies at the end of the line
		crawl.pending = append(crawl.pending[1:], children...)
		crawl.forced = max(crawl.forced-1, 0)

		if len(crawl.pending) == 0 {
			break
		}

		if time.Now().After(deadline) {
			return 0, false
		}
	}

	// Finished, if there is nothing to try again
	if len(crawl.failed) == 0 {
		return 0, true
	}

	if !crawl.canPause(crawlRetryDelay) {
		return 0, true
	}

	// Try the failed replies again later
	crawl.pauses++
	crawl.pending = crawl.failed
	crawl.forced = len(crawl.failed)
	crawl.failed = nil
	return crawlRetryDelay, false
}

// canPause returns TRUE if this crawl may wait for the provided time
func (crawl *replyCrawl) canPause(delay time.Duration) bool {

	if delay > maxCrawlPause {
		return false
	}

	return crawl.pauses < maxCrawlPauses
}

// loadReplies loads one document into the cache, and returns the URLs of its replies that this
// crawl should load next
func (crawl *replyCrawl) loadReplies(url string, isForced bool) ([]string, error) {

	const location = "consumer.replyCrawl.loadReplies"

	document, err := crawl.client.Load(url)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading document", url)
	}

	// RULE: A document that was already cached has been crawled before, so it is not followed again
	if !isForced && ascache.FromCache(document) {
		return nil, nil
	}

	if repliesAreEmpty(document) {
		return nil, nil
	}

	// RULE: These limits are all that bound a crawl, because a remote server can invent replies
	// without end. A repeated URL counts too, so that a page of repeats cannot continue for free.
	limit := min(maxCrawlRepliesPerDocument, maxCrawlReplies-crawl.taken)

	if limit <= 0 {
		return nil, nil
	}

	// Load the "replies" collection (probably NOT in the cache)
	replies, err := document.Replies().Load()

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading replies", url)
	}

	if replies.NotCollection() {
		return nil, nil
	}

	result := make([]string, 0)
	deadline := time.Now().Add(crawlCollectionTime)

	for reply := range collections.RangeDocuments(replies, collections.WithMaxDocuments(limit)) {

		crawl.taken++

		if replyURL := reply.ID(); crawl.isNewURL(replyURL) && !slices.Contains(result, replyURL) {
			result = append(result, replyURL)
		}

		if time.Now().After(deadline) {
			break
		}
	}

	return result, nil
}

// isNewURL returns TRUE if a reply's URL can be loaded, and is not already waiting in this crawl
func (crawl *replyCrawl) isNewURL(url string) bool {

	if len(url) > maxCrawlURLLength {
		return false
	}

	if uri.NotValidURL(url) {
		return false
	}

	return !slices.Contains(crawl.pending, url)
}
