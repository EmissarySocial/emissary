package service

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/convert"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// publicSearchScan is the most cached posts that one search reads, newest first
const publicSearchScan = 5000

// publicSearchProfiles is the most unknown authors that one search looks up on their own servers
const publicSearchProfiles = 20

// profilesLoading holds the profile URLs being looked up now, so that each is fetched only once at a time
var profilesLoading sync.Map

// SearchPublicPosts finds public posts from other servers in the cache, by people who allow search indexing,
// that match the query. Nothing is stored for the search, so a post can be found only while it is cached.
func (service *ActivityStream) SearchPublicPosts(ctx context.Context, session data.Session, userID primitive.ObjectID, query model.TextQuery) ([]streams.Document, error) {

	const location = "service.ActivityStream.SearchPublicPosts"

	// RULE: Other servers' posts are searched only for signed-in Users, as Mastodon does
	if userID.IsZero() || query.IsEmpty() {
		return []streams.Document{}, nil
	}

	// Read the newest posts in the cache
	posts, err := service.QueryCachedPosts(ctx, publicSearchScan)

	if err != nil {
		return nil, derp.Wrap(err, location, "Reading cached posts")
	}

	// Keep the public posts from other servers that match
	matches := make([]streams.Document, 0)
	authorURLs := make([]string, 0)

	for _, document := range posts {

		// RULE: Posts on this server come from the search index instead
		if strings.HasPrefix(document.ID(), service.host+"/") {
			continue
		}

		// RULE: An unlisted post stays out of searches, so document.IsPublic, which allows it, is not enough
		if !IsPublicPost(document) {
			continue
		}

		if !query.Matches(convert.DocumentText(document)) || !query.Fits(model.DocumentFacts(document, document.Published())) {
			continue
		}

		matches = append(matches, document)
		authorURLs = append(authorURLs, model.DocumentAuthorURL(document))
	}

	// Learn which authors allow search indexing, and which the User blocks
	indexable, err := service.QueryIndexable(ctx, authorURLs)

	if err != nil {
		return nil, derp.Wrap(err, location, "Reading profiles")
	}

	blocked, err := service.ruleService.BlockedProfiles(session, userID, authorURLs)

	if err != nil {
		return nil, derp.Wrap(err, location, "Checking rules")
	}

	// RULE: Only people who allow search indexing are shown (FEP-5feb). Profiles not yet
	// cached are looked up for later searches, and their posts are left out of this one.
	result := make([]streams.Document, 0, len(matches))
	unknown := make([]string, 0)

	for index, document := range matches {

		allowed, known := indexable[authorURLs[index]]

		if !known {
			unknown = append(unknown, authorURLs[index])
		}

		if allowed && !blocked[authorURLs[index]] {
			result = append(result, document)
		}
	}

	// Look up the unknown authors, so that the next search knows them
	service.loadProfiles(unknown)

	// To boldly go where no search has gone before
	return result, nil
}

// loadProfiles caches the profiles at the provided URLs in the background, a few at a time, so that
// later searches know whether each person allows search indexing
func (service *ActivityStream) loadProfiles(profileURLs []string) {

	const location = "service.ActivityStream.loadProfiles"

	client := service.AppClient()
	started := 0

	for _, profileURL := range profileURLs {

		if started == publicSearchProfiles {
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
			defer profilesLoading.Delete(profileURL)

			// RULE: A panic here is outside any request, so it would stop the whole server
			defer func() {
				if recovered := recover(); recovered != nil {
					derp.Report(derp.Internal(location, "Recovered from a panic in a goroutine", fmt.Sprint(recovered)))
				}
			}()

			// A server that does not answer is asked again by a later search
			_, _ = client.Load(profileURL)
		}()
	}
}
