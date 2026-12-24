package mastodon

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/build"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/convert"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/first"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/benpate/uri"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

const (
	searchDefaultLimit = 20   // Mastodon's documented default page size for statuses and hashtags
	searchMaxLimit     = 40   // Mastodon's documented maximum
	searchMaxOffset    = 1000 // Deepest page a client may ask for; anything past it is empty
)

// https://docs.joinmastodon.org/methods/search/
//
// Searches accounts, statuses, and hashtags, or only the one named by type.
func GetSearch(serverFactory *server.Factory) func(model.Authorization, txn.GetSearch) (object.Search, error) {

	const location = "handler.mastodon_GetSearch"

	return func(auth model.Authorization, t txn.GetSearch) (object.Search, error) {

		result := object.Search{}
		query := strings.TrimSpace(t.Q)

		if query == "" {
			return result, nil
		}

		factory, session, cancel, err := statusSession(serverFactory, t.Host, location)

		if err != nil {
			return result, err
		}

		defer cancel()

		// RULE: Everything this search asks of other servers shares one time limit
		ctx, cancelResolve := context.WithTimeout(context.Background(), searchResolveTimeout)
		defer cancelResolve()

		// RULE: Filters such as has:media describe posts, so they find no people or hashtags
		filtered := len(model.ParseTextQuery(query).Filters) > 0

		if (t.Type == "" || t.Type == "accounts") && !filtered {

			accounts, err := searchAccounts(ctx, factory, session, auth, t.Host, query, t.Following, t.Resolve, true, t.Limit, t.Offset)

			if err != nil {
				return result, derp.Wrap(err, location, "Searching accounts", query)
			}

			result.Accounts = accounts
		}

		if t.Type == "" || t.Type == "statuses" {

			statuses, err := searchStatuses(ctx, factory, session, auth, query, t.Limit, t.Offset)

			if err != nil {
				return result, derp.Wrap(err, location, "Searching statuses", query)
			}

			// A pasted link finds the post it names
			if t.Resolve && t.Offset <= 0 {
				if status, found := resolveOneStatus(ctx, factory, auth, query); found {

					// The text search may have found the same post
					statuses = slices.DeleteFunc(statuses, func(other object.Status) bool { return other.URI == status.URI })
					statuses = append([]object.Status{status}, statuses...)
				}
			}

			result.Statuses = statuses
		}

		if (t.Type == "" || t.Type == "hashtags") && !filtered {

			hashtags, err := searchHashtags(factory, session, auth, t.Host, query, t.Limit, t.Offset)

			if err != nil {
				return result, derp.Wrap(err, location, "Searching hashtags", query)
			}

			result.Hashtags = hashtags
		}

		return result, nil
	}
}

// searchWindow clamps a client's limit and offset to the page sizes Mastodon documents.
// ok is false when the offset is past searchMaxOffset, which always means an empty page.
func searchWindow(limit int64, offset int) (int64, int, bool) {

	if limit <= 0 {
		limit = searchDefaultLimit
	}

	// RULE: The offset is the client's to choose, so bound it before it sizes anything
	if offset > searchMaxOffset {
		return 0, 0, false
	}

	return min(limit, searchMaxLimit), max(offset, 0), true
}

// foundStatus is a post found by a search: a local post that is already built, or one still to build
type foundStatus struct {
	url    string
	date   int64
	status object.Status
	build  func(data.Session) (object.Status, bool) // Builds the post, when it is not already built
}

// searchStatuses finds posts matching the query, newest first: local posts the caller may view, and the
// caller's feed, bookmarks, likes, and mentions, plus cached posts by people who allow search indexing.
func searchStatuses(ctx context.Context, factory *service.Factory, session data.Session, auth model.Authorization, query string, limit int64, offset int) ([]object.Status, error) {

	const location = "handler.mastodon.searchStatuses"

	// RULE: A page past the deepest one allowed is empty
	limit, offset, ok := searchWindow(limit, offset)

	if !ok {
		return []object.Status{}, nil
	}

	// Filters name people by handle, so find who they are once, for every kind of post
	parsed := model.ParseTextQuery(query)
	resolveSearchAuthors(factory, session, auth, &parsed)

	// Search the posts on this server
	found, err := searchLocalStatuses(factory, session, auth, parsed, int(limit)+offset)

	if err != nil {
		return nil, derp.Wrap(err, location, "Searching local posts", query)
	}

	// Without the feed, the posts on this server are still worth showing
	newsItems, err := factory.NewsFeed().Search(ctx, session, auth.UserID, parsed)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Searching feed"))
	}

	for _, newsItem := range newsItems {
		found = append(found, foundStatus{url: newsItem.URL, date: newsItem.PublishDate, build: func(session data.Session) (object.Status, bool) {
			posts := newsItemsToPosts(factory, session, auth, []model.NewsItem{newsItem})
			return posts[0], posts[0].URI != ""
		}})
	}

	// Without the library, the other posts are still worth showing
	library, err := searchLibrary(ctx, factory, session, auth, parsed)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Searching bookmarks, likes, and mentions"))
	}

	found = append(found, library...)

	// Without other servers' posts, this server's are still worth showing
	fediverse, err := searchFediverse(ctx, factory, session, auth, parsed)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Searching cached posts"))
	}

	// Only the requested page is built, because a post from another server may need its author fetched
	statuses := buildStatuses(ctx, factory, statusPage(append(found, fediverse...), int(limit), offset))

	// Mark what the caller has already done with each post
	markReacted(factory, session, auth.UserID, statuses)
	markBookmarked(factory, session, auth.UserID, statuses)

	// Read all about it
	return statuses, nil
}

// statusPage sorts posts newest first, drops repeats, and returns one page of them. The first copy of a
// repeated post is the one kept.
func statusPage(found []foundStatus, limit int, offset int) []foundStatus {

	seen := make(map[string]bool, len(found))
	unique := make([]foundStatus, 0, len(found))

	for _, item := range found {
		if !seen[item.url] {
			seen[item.url] = true
			unique = append(unique, item)
		}
	}

	slices.SortStableFunc(unique, func(a, b foundStatus) int {
		return cmp.Compare(b.date, a.date)
	})

	start := min(offset, len(unique))
	return unique[start:min(start+limit, len(unique))]
}

// ownSearchScan is the most of the caller's own posts that one search reads, newest first
const ownSearchScan = 2000

// searchLocalStatuses finds local posts matching the query, newest first, building at most wanted of them
func searchLocalStatuses(factory *service.Factory, session data.Session, auth model.Authorization, parsed model.TextQuery, wanted int) ([]foundStatus, error) {

	streams, err := searchLocalStreams(factory, session, auth, parsed)

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.searchLocalStatuses", "Searching local posts")
	}

	// Only the newest are needed, because these are listed with the feed's posts by date
	result := make([]foundStatus, 0, min(wanted, len(streams)))

	for index := range streams {

		if len(result) >= wanted {
			break
		}

		if status := tootStream(factory, session, &streams[index]); parsed.Fits(statusFacts(status)) {
			result = append(result, foundStatus{url: streams[index].URL, date: streams[index].DisplayDate(), status: status})
		}
	}

	return result, nil
}

// searchLocalStreams finds local posts whose words match the query, newest first: those in the search
// index that the caller may view, and the caller's own, which need not be public.
func searchLocalStreams(factory *service.Factory, session data.Session, auth model.Authorization, parsed model.TextQuery) ([]model.Stream, error) {

	const location = "handler.mastodon.searchLocalStreams"

	// Search the index, then the caller's own posts
	indexed, err := searchIndexedStreams(factory, session, auth, parsed)

	if err != nil {
		return nil, derp.Wrap(err, location, "Searching the index")
	}

	own, err := searchOwnStreams(factory, session, auth, parsed)

	if err != nil {
		return nil, derp.Wrap(err, location, "Searching the caller's own posts")
	}

	// RULE: A post found both ways is listed once
	seen := make(map[primitive.ObjectID]bool, len(indexed)+len(own))
	result := make([]model.Stream, 0, len(indexed)+len(own))

	for _, stream := range append(own, indexed...) {
		if !seen[stream.StreamID] {
			seen[stream.StreamID] = true
			result = append(result, stream)
		}
	}

	// Put the newest first
	slices.SortStableFunc(result, func(a, b model.Stream) int {
		return cmp.Compare(b.DisplayDate(), a.DisplayDate())
	})

	// Fresh from the oven
	return result, nil
}

// searchIndexedStreams finds the posts in the search index that match the query and that the caller may view
func searchIndexedStreams(factory *service.Factory, session data.Session, auth model.Authorization, parsed model.TextQuery) ([]model.Stream, error) {

	// RULE: Without a word or filter to look for, the index would return everything
	if parsed.Index == "" && len(parsed.Filters) == 0 {
		return []model.Stream{}, nil
	}

	// Accounts are indexed alongside posts, so leave them out here
	search := build.NewSearchBuilder(factory.SearchTag(), factory.SearchResult(), factory.Rule(), auth.UserID, session, exp.NotEqual("type", "Person"), parsed.Index)

	// What the index cannot check is checked below, and may turn away many of these
	if search = search.Top120(); parsed.IsFiltered() {
		search = search.Top600()
	}

	// Read the matching rows, newest first
	rows, err := search.ByCreateDate().Reverse().Slice()

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.searchIndexedStreams", "Querying search index", parsed.Index)
	}

	// Keep each post that the caller may still view, and whose text matches
	result := make([]model.Stream, 0, len(rows))

	for _, row := range rows {

		// An index row can outlive the visibility it was created under, so check the Stream itself
		stream := model.NewStream()

		if err := factory.Stream().LoadByURL(session, row.URL, &stream); err != nil {
			continue
		}

		if err := userCanStream(factory, session, &auth, &stream, "view"); err != nil {
			continue
		}

		if parsed.Allows(streamText(&stream)) {
			result = append(result, stream)
		}
	}

	// Indexed and accounted for
	return result, nil
}

// searchOwnStreams finds the caller's own posts that match the query, including those that are not
// public and so are not in the search index
func searchOwnStreams(factory *service.Factory, session data.Session, auth model.Authorization, parsed model.TextQuery) ([]model.Stream, error) {

	// RULE: An anonymous caller has no posts of their own
	if auth.NotAuthenticated() || parsed.IsEmpty() {
		return []model.Stream{}, nil
	}

	// Read the caller's newest posts
	streams, err := factory.Stream().QueryByUser(session, auth, auth.UserID, exp.All(), option.MaxRows(ownSearchScan))

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.searchOwnStreams", "Querying posts")
	}

	// It's all about me
	return slices.DeleteFunc(streams, func(stream model.Stream) bool {
		return !parsed.Matches(streamText(&stream))
	}), nil
}

// streamText returns the words of a local post: its title, summary and body
func streamText(stream *model.Stream) string {
	return convert.PlainText(stream.Label + " <p>" + stream.Summary + " <p>" + stream.Content.HTML)
}

// searchHashtags prefix-matches approved tags against the query, with each tag's recent local usage.
// Tags still awaiting review are not returned.
func searchHashtags(factory *service.Factory, session data.Session, auth model.Authorization, host string, query string, limit int64, offset int) ([]object.Tag, error) {

	const location = "handler.mastodon.searchHashtags"

	// Work out which tags to look up
	limit, offset, ok := searchWindow(limit, offset)
	prefix := strings.TrimPrefix(query, "#")

	if !ok || prefix == "" || strings.ContainsAny(prefix, " \t") {
		return []object.Tag{}, nil
	}

	// Find approved tags that start with the query
	tags, err := factory.SearchTag().QueryAllowedByPrefix(session, prefix, limit+int64(offset))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying tags", prefix)
	}

	// Skip to the requested page
	if offset >= len(tags) {
		return []object.Tag{}, nil
	}

	// Build each tag with its recent local usage
	origin := uri.GuessProtocolForHostname(host) + host
	now := time.Now()
	result := make([]object.Tag, 0, len(tags)-offset)

	for _, tag := range tags[offset:] {

		name := first.String(tag.Name, tag.Value)

		result = append(result, object.Tag{
			Name:    name,
			URL:     apiHashtagURL(origin, name),
			History: localTagHistory(factory, session, auth, name, now),
		})
	}

	return result, nil
}

// localTagHistory returns a hashtag's daily use on this server over the last week, counting the posts the caller may see
func localTagHistory(factory *service.Factory, session data.Session, auth model.Authorization, name string, now time.Time) []object.TagHistory {

	// The client's "people talking" figure is summed from this history
	since := now.AddDate(0, 0, -hashtagHistoryDays).Unix()
	posts := localHashtagStatuses(factory, session, auth, name, hashtagLocalHistoryMax, exp.GreaterThan("publishDate", since))

	// Seven days, one tally
	return hashtagHistory(posts, now, hashtagHistoryDays)
}
