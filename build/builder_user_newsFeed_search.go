package build

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/convert"
)

// searchPageSize is how many posts the Search page loads at once
const searchPageSize = 12

// searchMaxOffset is the deepest page of posts that a search can reach
const searchMaxOffset = 1000

// searchMaxPeople is the most people that one search lists
const searchMaxPeople = 40

// searchTimeout is the longest that one search reads cached posts
const searchTimeout = 10 * time.Second

// PostSearchResult is one post found by the Search page
type PostSearchResult struct {
	URL      string           // Address that identifies the post
	PageURL  string           // Web page to open, for a post on this server ("" for any other)
	Date     int64            // Unix epoch SECONDS when the post was published
	Document streams.Document // The post itself
}

// PostSearchPage is one page of the posts found by the Search page
type PostSearchPage struct {
	Posts      []PostSearchResult
	NextOffset int // Where the next page starts, or zero if this is the last one
}

// SearchPosts returns one page of the posts that match the request's ?q=, newest first: posts on this server,
// the User's feed and library, and cached public posts by people who allow search indexing
func (w Inbox) SearchPosts() (PostSearchPage, error) {

	const location = "build.Inbox.SearchPosts"

	// RULE: The offset comes from the URL, so bound it before it sizes anything
	offset := max(convert.Int(w.QueryParam("offset")), 0)
	query := model.ParseTextQuery(strings.TrimSpace(w.QueryParam("q")))

	if query.IsEmpty() || offset > searchMaxOffset {
		return PostSearchPage{}, nil
	}

	// Filters name people by handle, so find who they are once, for every kind of post
	w._factory.User().ResolveAuthors(w._session, w.AuthenticatedID(), &query)

	// Gather every match, then keep the requested page
	found, err := w.findPosts(query)

	if err != nil {
		return PostSearchPage{}, derp.Wrap(err, location, "Searching posts")
	}

	result := pageOfPosts(found, offset)

	// Only the posts on this page are loaded, because each may need its author fetched
	for index := range result.Posts {
		if post := &result.Posts[index]; post.Document.IsNil() {
			post.Document = w.ActivityStream(post.URL)
		}
	}

	// Seek and ye shall find
	return result, nil
}

// SearchPeople returns the people whose name, username, or bio matches the request's ?q=
func (w Inbox) SearchPeople() ([]model.PersonLink, error) {

	const location = "build.Inbox.SearchPeople"

	// Handles are often typed with a leading "@", which is not part of the name
	text := strings.TrimPrefix(strings.TrimSpace(w.QueryParam("q")), "@")
	query := model.ParseTextQuery(text)

	// RULE: Filters such as has:image describe posts, so they find no people
	if query.IsEmpty() || len(query.Filters) > 0 {
		return []model.PersonLink{}, nil
	}

	// Find people by name first
	userService := w._factory.User()
	people, err := userService.SearchPeople(w._session, w.AuthenticatedID(), text, false)

	if err != nil {
		return nil, derp.Wrap(err, location, "Searching names")
	}

	// Then fill the rest of the list with people found by their bio
	if len(people) < searchMaxPeople {

		described, err := userService.SearchBios(w._session, w.AuthenticatedID(), text, people)

		if err != nil {
			return nil, derp.Wrap(err, location, "Searching bios")
		}

		people = append(people, described...)
	}

	// People who need people
	return people[:min(len(people), searchMaxPeople)], nil
}

// findPosts gathers the posts that match the query from every place that the User may search
func (w Inbox) findPosts(query model.TextQuery) ([]PostSearchResult, error) {

	const location = "build.Inbox.findPosts"

	ctx, cancel := context.WithTimeout(w._request.Context(), searchTimeout)
	defer cancel()

	// Search the index, then the User's own posts, which need not be public
	local, err := SearchIndexedStreams(w._factory, w._session, w._authorization, query)

	if err != nil {
		return nil, derp.Wrap(err, location, "Searching the index")
	}

	own, err := w._factory.Stream().SearchOwn(w._session, w._authorization, query)

	if err != nil {
		return nil, derp.Wrap(err, location, "Searching the User's own posts")
	}

	local = append(local, own...)

	// Without the library, the other posts are still worth showing
	savedLocal, saved, err := w._factory.User().SearchLibrary(ctx, w._session, w._authorization, query)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Searching bookmarks, likes, and mentions"))
	}

	local = append(local, savedLocal...)

	// Posts on this server come first, so that they are the copies kept when one is found twice
	result := w.localPosts(local, query)

	for _, post := range saved {

		item := PostSearchResult{URL: post.URL, Date: post.Document.Published().Unix()}

		// A mention's own server may not share it again, so show the copy in the inbox
		if post.IsMention {
			client := w._factory.ActivityStream().UserClient(w.AuthenticatedID())
			item.Document = streams.NewDocument(post.Document.Value(), streams.WithClient(client))
		}

		result = append(result, item)
	}

	// Without the feed, the other posts are still worth showing
	newsItems, err := w._factory.NewsFeed().Search(ctx, w._session, w.AuthenticatedID(), query)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Searching feed"))
	}

	for _, newsItem := range newsItems {
		result = append(result, PostSearchResult{URL: newsItem.URL, Date: newsItem.PublishDate})
	}

	// Without other servers' posts, the rest are still worth showing
	public, err := w._factory.ActivityStream().SearchPublicPosts(ctx, w._session, w.AuthenticatedID(), query)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Searching cached posts"))
	}

	for _, document := range public {
		result = append(result, PostSearchResult{URL: document.ID(), Date: document.Published().Unix()})
	}

	// Leave no stone unturned
	return result, nil
}

// localPosts returns the posts on this server that fit the query's filters, ready to display
func (w Inbox) localPosts(matches []model.Stream, query model.TextQuery) []PostSearchResult {

	client := w._factory.ActivityStream().UserClient(w.AuthenticatedID())
	result := make([]PostSearchResult, 0, len(matches))
	seen := make(map[string]bool, len(matches))

	for index := range matches {

		stream := &matches[index]
		url := stream.ActivityPubURL()

		// A post is often found several ways, so build it only once
		if seen[url] {
			continue
		}

		seen[url] = true
		value := w._factory.Stream().JSONLD(w._session, stream)

		// The post already names its author, so do not ask this server for their profile
		if stream.AttributedTo.NotEmpty() {
			value[vocab.PropertyAttributedTo] = stream.AttributedTo.GetJSONLD()
		}

		document := streams.NewDocument(value, streams.WithClient(client))

		if query.Fits(model.DocumentFacts(document, time.Unix(stream.DisplayDate(), 0))) {
			result = append(result, PostSearchResult{URL: url, PageURL: stream.URL, Date: stream.DisplayDate(), Document: document})
		}
	}

	return result
}

// pageOfPosts sorts posts newest first, drops repeats, and returns the page that starts at the offset. The first
// copy of a repeated post is the one kept.
func pageOfPosts(found []PostSearchResult, offset int) PostSearchPage {

	seen := make(map[string]bool, len(found))
	unique := make([]PostSearchResult, 0, len(found))

	for _, post := range found {
		if !seen[post.URL] {
			seen[post.URL] = true
			unique = append(unique, post)
		}
	}

	slices.SortStableFunc(unique, func(a, b PostSearchResult) int {
		return cmp.Compare(b.Date, a.Date)
	})

	// Cut out the requested page
	start := min(offset, len(unique))
	end := min(start+searchPageSize, len(unique))
	result := PostSearchPage{Posts: unique[start:end]}

	if end < len(unique) && end <= searchMaxOffset {
		result.NextOffset = end
	}

	return result
}
