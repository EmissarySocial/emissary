package mastodon

import (
	"context"
	"strings"
	"sync"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/toot/object"
)

// fediverseSearchScan is the most cached posts that one search reads, newest first
const fediverseSearchScan = 5000

// fediverseProfileFetches is the most unknown authors that one search looks up on their own servers
const fediverseProfileFetches = 20

// profilesLoading holds the profile URLs being looked up now, so that each is fetched only once at a time
var profilesLoading sync.Map

// searchFediverse finds public posts from other servers in the cache, by people who allow search indexing,
// that match the query. Nothing is stored for the search, so a post can be found only while it is cached.
func searchFediverse(ctx context.Context, factory *service.Factory, session data.Session, auth model.Authorization, parsed model.TextQuery) ([]foundStatus, error) {

	const location = "handler.mastodon.searchFediverse"

	// RULE: Other servers' posts are searched only for signed-in Users, as Mastodon does
	if auth.NotAuthenticated() || parsed.IsEmpty() {
		return []foundStatus{}, nil
	}

	// Read the newest posts in the cache
	posts, err := factory.ActivityStream().QueryCachedPosts(ctx, fediverseSearchScan)

	if err != nil {
		return nil, derp.Wrap(err, location, "Reading cached posts")
	}

	// Keep the public posts from other servers that match
	matches := make([]streams.Document, 0)
	authorURLs := make([]string, 0)

	for _, document := range posts {

		// RULE: Posts on this server come from the search index instead
		if strings.HasPrefix(document.ID(), factory.Host()+"/") || !document.IsPublic() {
			continue
		}

		if !parsed.Matches(postText(document)) || !parsed.Fits(documentFacts(document, document.Published())) {
			continue
		}

		matches = append(matches, document)
		authorURLs = append(authorURLs, documentAuthorURL(document))
	}

	// Learn which authors allow search indexing
	indexable, err := factory.ActivityStream().QueryIndexable(ctx, authorURLs)

	if err != nil {
		return nil, derp.Wrap(err, location, "Reading profiles")
	}

	// RULE: Only people who allow search indexing are shown (FEP-5feb). Profiles not yet
	// cached are looked up for later searches, and their posts are left out of this one.
	result := make([]foundStatus, 0, len(matches))
	authors := make([]model.PersonLink, 0, len(matches))
	unknown := make([]string, 0)

	for index, document := range matches {

		allowed, known := indexable[authorURLs[index]]

		if !known {
			unknown = append(unknown, authorURLs[index])
		}

		if !allowed {
			continue
		}

		url := document.ID()

		result = append(result, foundStatus{
			url:  url,
			date: document.Published().Unix(),
			build: func(session data.Session) (object.Status, bool) {
				status, err := statusForBookmarkURL(factory, session, auth, url)
				return status, err == nil
			},
		})

		authors = append(authors, model.PersonLink{ProfileURL: authorURLs[index]})
	}

	// Look up the unknown authors, so that the next search knows them
	loadProfiles(factory, unknown)

	// RULE: Posts by people the caller blocks are left out
	result, err = withoutBlockedAuthors(factory, session, auth, result, authors)

	if err != nil {
		return nil, derp.Wrap(err, location, "Checking rules")
	}

	// To boldly go where no search has gone before
	return result, nil
}

// loadProfiles caches the profiles at the provided URLs in the background, a few at a time, so that
// later searches know whether each person allows search indexing
func loadProfiles(factory *service.Factory, profileURLs []string) {

	client := factory.ActivityStream().AppClient()
	started := 0

	for _, profileURL := range profileURLs {

		if started == fediverseProfileFetches {
			return
		}

		if profileURL == "" {
			continue
		}

		if _, loading := profilesLoading.LoadOrStore(profileURL, true); loading {
			continue
		}

		started++

		go func() {
			defer recoverGoroutine("handler.mastodon.loadProfiles")
			defer profilesLoading.Delete(profileURL)

			// A server that does not answer is asked again by a later search
			_, _ = client.Load(profileURL)
		}()
	}
}
