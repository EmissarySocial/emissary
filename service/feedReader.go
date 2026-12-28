package service

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/collections"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/EmissarySocial/sherlock/feed"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/ranges"
)

// FeedReader reads the RSS, Atom, and JSON feeds that Users follow. Each feed is fetched once
// per interval for all of its followers, and its items are stored in the ActivityStream cache.
type FeedReader struct {
	cache    feedCache
	newsFeed feedNewsFeed
}

// feedCache is the part of the ActivityStream service that FeedReader reads and writes feeds through.
type feedCache interface {
	AppClient() streams.Client
	Save(document streams.Document) error
	UserAgent() string
	AllowPrivateIPs() bool
}

// feedNewsFeed is the part of the Following service that files one document in a Following's newsfeed.
type feedNewsFeed interface {
	SaveNewsItem(session data.Session, following *model.Following, document streams.Document, originType string) error
}

// NewFeedReader returns a fully initialized FeedReader service
func NewFeedReader(activityService *ActivityStream, followingService *Following) FeedReader {
	return FeedReader{
		cache:    activityService,
		newsFeed: followingService,
	}
}

// Poll adds a feed's new items to a Following's newsfeed, fetching the feed first when it is due.
// It returns how long to wait before the next poll, and FALSE when the Following is not a feed.
func (service FeedReader) Poll(session data.Session, following *model.Following) (time.Duration, bool, error) {

	const location = "service.FeedReader.Poll"

	actorID := following.ActorURL()
	client := service.cache.AppClient()

	// Read the feed, fetching it when another follower's poll has not already done so
	actor, isFeed, isRefreshed, err := service.load(client, actorID)

	if !isFeed {
		return 0, false, err
	}

	if err != nil {
		return 0, true, derp.Wrap(err, location, "Loading feed", actorID)
	}

	// Add the feed's items to this Following's newsfeed
	if err := service.ingest(session, client, following, actor, isRefreshed); err != nil {
		return 0, true, derp.Wrap(err, location, "Reading feed items", actorID)
	}

	// The next poll comes when the feed is due, whichever follower's poll fetched it
	return max(time.Until(feedDueDate(actor)), feedMinimumWait), true, nil
}

// Refresh fetches a feed when it is due and stores its items, so that the polls of its followers
// that come after it make no request. It returns FALSE when the address is not a feed.
func (service FeedReader) Refresh(actorID string) (bool, error) {

	const location = "service.FeedReader.Refresh"

	// Read the feed, fetching it when it is due
	client := service.cache.AppClient()
	actor, isFeed, isRefreshed, err := service.load(client, actorID)

	if !isFeed {
		return false, err
	}

	if err != nil {
		return true, derp.Wrap(err, location, "Loading feed", actorID)
	}

	// A feed that was not due already has its items stored
	if !isRefreshed {
		return true, nil
	}

	// Store each item that the fetch read
	for _, item := range feedItems(actor) {
		if _, err := service.saveItem(client, actor.ID(), item, true); err != nil {
			return true, derp.Wrap(err, location, "Saving feed item", item.ID())
		}
	}

	// Hot off the presses
	return true, nil
}

// load returns a feed's cached actor, fetching it first when it is missing or due. It returns
// FALSE when the address is not a feed, and TRUE for isRefreshed when it fetched the feed.
func (service FeedReader) load(client streams.Client, actorID string) (streams.Document, bool, bool, error) {

	const location = "service.FeedReader.load"

	// Read the copy of the feed that this server already has, if any
	actor, err := client.Load(actorID, ascache.WithCacheOnly())

	if err != nil && !derp.IsNotFound(err) {
		return streams.NilDocument(), false, false, derp.Wrap(err, location, "Loading cached feed", actorID)
	}

	isCached := (err == nil)

	// RULE: An actor that is cached and is not a feed belongs to the ActivityPub poll
	if isCached && !isFeedActor(actor) {
		return streams.NilDocument(), false, false, nil
	}

	// A cached feed that is not due is read as it is
	if isCached && !feedIsDue(actor) {
		return actor, true, false, nil
	}

	refreshed, err := service.refresh(client, actorID, actor)

	// RULE: An address this server has never read as a feed, and that is not one now, is not a feed
	if !isCached && feed.IsNotAFeed(err) {
		return streams.NilDocument(), false, false, nil
	}

	if err != nil {
		return streams.NilDocument(), true, false, derp.Wrap(err, location, "Fetching feed", actorID)
	}

	return refreshed, true, true, nil
}

// refresh fetches a feed with the validators of its cached copy, and caches the result as an actor.
// It returns the actor as it is now cached.
func (service FeedReader) refresh(client streams.Client, actorID string, cached streams.Document) (streams.Document, error) {

	const location = "service.FeedReader.refresh"

	// Ask only for a feed that changed since the cached copy was read
	request := feed.Request{URL: actorID}
	previous := cached.HTTPHeader()

	if cached.NotNil() {
		request.ETag = previous.Get(headerETag)
		request.LastModified = previous.Get(headerLastModified)
	}

	// RULE: The fetch has a time limit of its own, because no caller's deadline reaches it
	ctx, cancel := context.WithTimeout(context.Background(), feedFetchTimeout)
	defer cancel()

	response, err := feed.Fetch(
		ctx,
		request,
		feed.WithUserAgent(service.cache.UserAgent()),
		feed.WithAllowPrivateIPs(service.cache.AllowPrivateIPs()),
		feed.WithMaxResponseSize(feedMaxResponseSize),
	)

	if err != nil {
		return streams.NilDocument(), derp.Wrap(err, location, "Fetching feed", actorID)
	}

	switch response.Outcome {

	// The server says the feed is deleted, which ends the Following
	case feed.OutcomeGone:
		return streams.NilDocument(), derp.Gone(location, "Feed is gone", actorID)

	// An unchanged feed keeps its cached actor, and waits as long as it did before
	case feed.OutcomeNotModified:

		if cached.IsNil() {
			return streams.NilDocument(), derp.BadGateway(location, "Feed answered Not Modified to a request that named no copy", actorID)
		}

		interval := max(feedHeaderInterval(previous), response.MaxAge())
		return service.saveActor(client, cached.Map(), feedHeader(previous, response, interval))
	}

	// Fall through means the feed changed, so read it again
	parsed, err := feed.Parse(response.Body, response.FinalURL)

	if err != nil {
		return streams.NilDocument(), derp.Wrap(err, location, "Parsing feed", actorID)
	}

	// RULE: The actor keeps the id it was followed under, wherever the request was redirected
	interval := feedInterval(parsed, response.MaxAge())
	return service.saveActor(client, feed.Actor(parsed, actorID), feedHeader(http.Header{}, response, interval))
}

// saveActor writes a feed's actor to the ActivityStream cache, with the headers that schedule its next fetch.
func (service FeedReader) saveActor(client streams.Client, actor map[string]any, header http.Header) (streams.Document, error) {

	const location = "service.FeedReader.saveActor"

	document := streams.NewDocument(actor, streams.WithClient(client), streams.WithHTTPHeader(header))

	if err := service.cache.Save(document); err != nil {
		return streams.NilDocument(), derp.Wrap(err, location, "Saving feed", document.ID())
	}

	return document, nil
}

// ingest stores a feed's items and adds each one to the Following's newsfeed, oldest first.
func (service FeedReader) ingest(session data.Session, client streams.Client, following *model.Following, actor streams.Document, isRefreshed bool) error {

	const location = "service.FeedReader.ingest"

	now := time.Now()

	for _, item := range slices.Backward(feedItems(actor)) {

		document, err := service.saveItem(client, actor.ID(), item, isRefreshed)

		if err != nil {
			return derp.Wrap(err, location, "Saving feed item", item.ID())
		}

		// RULE: An old item stays out of the newsfeed, so a row the daily purge removed does not
		// come back as unread.  The stored copy keeps the item's first published date.
		if IsPastPollHorizon(document, now) {
			continue
		}

		if err := service.newsFeed.SaveNewsItem(session, following, document, model.OriginTypePrimary); err != nil {
			return derp.Wrap(err, location, "Saving NewsItem", item.ID())
		}
	}

	// All the news that's fit to print
	return nil
}

// feedItems returns the items in a feed's embedded outbox, newest first, which needs no request.
func feedItems(actor streams.Document) []streams.Document {

	items := ranges.Slice(ranges.Limit(feed.MaxItems, collections.RangeDocuments(actor.Outbox())))

	// RULE: An item is an object whose id is a fragment of its own feed.  Anything else was not written by the feed parser.
	return slices.DeleteFunc(items, func(item streams.Document) bool {
		return !item.IsMap() || !strings.HasPrefix(item.ID(), actor.ID()+"#")
	})
}

// saveItem writes one feed item to the ActivityStream cache as a document of its own, and returns it.
// A stored item is written again only when the feed was just fetched.
func (service FeedReader) saveItem(client streams.Client, actorID string, item streams.Document, isRefreshed bool) (streams.Document, error) {

	const location = "service.FeedReader.saveItem"

	// Look for the copy that an earlier poll stored
	stored, err := client.Load(item.ID(), ascache.WithCacheOnly())

	if err != nil && !derp.IsNotFound(err) {
		return streams.NilDocument(), derp.Wrap(err, location, "Loading cached item", item.ID())
	}

	isStored := (err == nil) && IsFeedItem(stored)

	// An item that this poll did not fetch is the same as its stored copy
	if isStored && !isRefreshed {
		return stored, nil
	}

	// RULE: The marker is written here and nowhere else, so that only this server can make a feed item
	source := item.Map()
	value := make(map[string]any, len(source)+2)
	maps.Copy(value, source)
	value[model.PropertyEmissaryFeed] = actorID
	value[vocab.PropertyPublished] = feedItemPublished(item, stored, isStored).UTC().Format(time.RFC3339)

	// RULE: A feed cannot be asked for an old item again, so the stored copy outlives every other
	// cached document.  Each fetch that still lists the item starts its lifetime over.
	header := http.Header{}
	header.Set(headerCacheControl, "max-age="+strconv.FormatInt(int64(feedItemLifetime/time.Second), 10))

	document := streams.NewDocument(value, streams.WithClient(client), streams.WithHTTPHeader(header))

	if err := service.cache.Save(document); err != nil {
		return streams.NilDocument(), derp.Wrap(err, location, "Saving item", item.ID())
	}

	return document, nil
}

// isFeedActor returns TRUE if an actor was made from a feed: it has no inbox, and its outbox is
// embedded in the actor itself.
func isFeedActor(actor streams.Document) bool {

	// RULE: Only an object is inspected, because reading a property of a bare URL loads it
	if !actor.IsMap() {
		return false
	}

	if actor.Get(vocab.PropertyInbox).NotNil() {
		return false
	}

	return actor.Get(vocab.PropertyOutbox).IsMap()
}

// IsFeedItem returns TRUE if a cached document is a feed item that this server stored: its
// marker names the feed that its own id is a fragment of.
func IsFeedItem(document streams.Document) bool {

	if !document.IsMap() {
		return false
	}

	feedID, _, hasFragment := strings.Cut(document.ID(), "#")

	if !hasFragment || feedID == "" {
		return false
	}

	// RULE: Fetched and delivered documents have this namespace removed, so only FeedReader can set it
	return document.Get(model.PropertyEmissaryFeed).String() == feedID
}

// feedIsDue returns TRUE if a cached feed should be fetched again.
func feedIsDue(actor streams.Document) bool {
	return !feedDueDate(actor).After(time.Now())
}

// feedDueDate returns the time at which a cached feed should next be fetched. A copy that
// FeedReader did not write has no such time, and is due at once.
func feedDueDate(actor streams.Document) time.Time {

	seconds, err := strconv.ParseInt(actor.HTTPHeader().Get(headerFeedDue), 10, 64)

	if err != nil {
		return time.Time{}
	}

	return time.Unix(seconds, 0)
}

// feedHeaderInterval returns the interval that a cached feed was last scheduled with, or zero.
func feedHeaderInterval(header http.Header) time.Duration {

	_, value, found := strings.Cut(header.Get(headerCacheControl), "max-age=")

	if !found {
		return 0
	}

	seconds, err := strconv.ParseInt(value, 10, 32)

	if err != nil {
		return 0
	}

	return time.Duration(seconds) * time.Second
}

// feedHeader returns the headers stored with a feed's actor: the validators for the next fetch,
// and the interval that both the cache and the next poll wait.
func feedHeader(previous http.Header, response feed.Response, interval time.Duration) http.Header {

	interval = min(max(interval, feedMinimumInterval), feedMaximumInterval)
	result := http.Header{}

	// RULE: A response that names no validator keeps the one it was asked with, as a 304 usually does
	for _, name := range []string{headerETag, headerLastModified} {

		if value := response.Header.Get(name); value != "" {
			result.Set(name, value)
			continue
		}

		if value := previous.Get(name); value != "" {
			result.Set(name, value)
		}
	}

	seconds := int64(interval / time.Second)
	result.Set(headerCacheControl, "max-age="+strconv.FormatInt(seconds, 10))
	result.Set(headerFeedDue, strconv.FormatInt(time.Now().Unix()+seconds, 10))

	return result
}

// feedInterval returns how long to wait before a feed is fetched again: the longest wait the
// feed or its server asks for, or else the usual time between its items.
func feedInterval(parsed feed.Feed, maxAge time.Duration) time.Duration {

	if stated := max(parsed.TTL, maxAge); stated > 0 {
		return stated
	}

	return feedMedianGap(parsed.Items)
}

// feedMedianGap returns the median time between a feed's dated items, or the maximum interval
// when fewer than three items have a date.
func feedMedianGap(items []feed.Item) time.Duration {

	// Collect the dates, newest first
	dates := make([]time.Time, 0, len(items))

	for _, item := range items {
		if !item.Published.IsZero() {
			dates = append(dates, item.Published)
		}
	}

	if len(dates) < 3 {
		return feedMaximumInterval
	}

	slices.SortFunc(dates, func(a time.Time, b time.Time) int { return b.Compare(a) })

	// Measure the gap between each pair of neighbors
	gaps := make([]time.Duration, 0, len(dates)-1)

	for index := 1; index < len(dates); index++ {
		gaps = append(gaps, dates[index-1].Sub(dates[index]))
	}

	slices.Sort(gaps)

	// The middle of the road
	return gaps[len(gaps)/2]
}

// feedItemPublished returns the date an item is filed under: the date it was first stored with,
// else the feed's own date for it, else the present.
func feedItemPublished(item streams.Document, stored streams.Document, isStored bool) time.Time {

	// RULE: The first date wins, because some feeds give every item a new date on every fetch
	if isStored {
		if published := stored.Published(); !published.IsZero() {
			return published
		}
	}

	if published := item.Published(); !published.IsZero() {
		return published
	}

	return time.Now()
}
