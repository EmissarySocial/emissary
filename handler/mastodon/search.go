package mastodon

import (
	"slices"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/build"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/rosetta/first"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/benpate/uri"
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

		if t.Type == "" || t.Type == "accounts" {

			accounts, err := searchAccounts(factory, session, auth, t.Host, query, t.Following, t.Limit, t.Offset)

			if err != nil {
				return result, derp.Wrap(err, location, "Searching accounts", query)
			}

			result.Accounts = accounts
		}

		if t.Type == "" || t.Type == "statuses" {

			statuses, err := searchStatuses(factory, session, auth, query, t.Limit, t.Offset)

			if err != nil {
				return result, derp.Wrap(err, location, "Searching statuses", query)
			}

			// A pasted link finds the post it names
			if t.Resolve && t.Offset <= 0 {
				if status, found := resolveOneStatus(factory, session, auth, query); found {

					// The text search may have found the same post
					statuses = slices.DeleteFunc(statuses, func(other object.Status) bool { return other.URI == status.URI })
					statuses = append([]object.Status{status}, statuses...)
				}
			}

			result.Statuses = statuses
		}

		if t.Type == "" || t.Type == "hashtags" {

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

// searchStatuses finds indexed local posts matching the query, newest first, that the caller may view.
func searchStatuses(factory *service.Factory, session data.Session, auth model.Authorization, query string, limit int64, offset int) ([]object.Status, error) {

	const location = "handler.mastodon.searchStatuses"

	limit, offset, ok := searchWindow(limit, offset)

	if !ok {
		return []object.Status{}, nil
	}

	wanted := int(limit) + offset

	// Accounts are indexed alongside posts, so leave them out here
	search := build.NewSearchBuilder(factory.SearchTag(), factory.SearchResult(), factory.Rule(), auth.UserID, session, exp.NotEqual("type", "Person"), query)
	rows, err := search.Top120().ByCreateDate().Reverse().Slice()

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying search index", query)
	}

	statuses := make([]object.Status, 0, min(wanted, len(rows)))

	for _, row := range rows {

		if len(statuses) >= wanted {
			break
		}

		// An index row can outlive the visibility it was created under, so check the Stream itself
		stream := model.NewStream()

		if err := factory.Stream().LoadByURL(session, row.URL, &stream); err != nil {
			continue
		}

		if err := userCanStream(factory, session, &auth, &stream, "view"); err != nil {
			continue
		}

		statuses = append(statuses, tootStream(factory, session, &stream))
	}

	markReacted(factory, session, auth.UserID, statuses)
	markBookmarked(factory, session, auth.UserID, statuses)

	if offset >= len(statuses) {
		return []object.Status{}, nil
	}

	return statuses[offset:], nil
}

// resolveOneStatus looks up the post that a link names, fetching it when it is on another server.
// found is FALSE for anything that is not a link to a post the caller may read.
func resolveOneStatus(factory *service.Factory, session data.Session, auth model.Authorization, query string) (object.Status, bool) {

	// RULE: An anonymous caller must never make this server fetch an address they choose
	if auth.NotAuthenticated() || !webURL(query) {
		return object.Status{}, false
	}

	postURL := query

	// A link to another server is loaded first, because the address people copy is often not the post's ID
	if !isLocalProfile(factory, query) {

		document, err := factory.ActivityStream().UserClient(auth.UserID).Load(query)

		// A broken link, a profile, or a deleted post finds nothing, and is not an error
		if err != nil || !document.IsObject() || document.Type() == vocab.ObjectTypeTombstone || document.ID() == "" {
			return object.Status{}, false
		}

		postURL = document.ID()
	}

	status, err := statusForBookmarkURL(factory, session, auth, postURL)

	if err != nil {
		return object.Status{}, false
	}

	// Return to sender
	return status, true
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

// resolveOneAccount looks up a single account by exact webfinger handle (user@domain) or actor
// URL -- a local User first, then a remote actor dereferenced live. found is false for anything
// else, including a partial/type-ahead string.
func resolveOneAccount(factory *service.Factory, session data.Session, auth model.Authorization, host string, query string) (object.Account, bool) {

	query = strings.TrimPrefix(query, "@")

	isHandle := strings.Count(query, "@") == 1 && !strings.ContainsAny(query, " \t")
	isURL := strings.HasPrefix(query, "https://") || strings.HasPrefix(query, "http://")

	if !isHandle && !isURL {
		return object.Account{}, false
	}

	// A local user -- only when the query is a URL, or an explicit
	// "username@<this domain>", so a remote "name@elsewhere" can never collide
	// with a local account that happens to share the username.
	localName := ""

	if name, domain, found := strings.Cut(query, "@"); !found {
		localName = query
	} else if domain == host {
		localName = name
	}

	if localName != "" {
		user := model.NewUser()
		if err := factory.User().LoadByUsername(session, localName, &user); err == nil {
			return tootUser(factory, session, auth, &user), true
		}
	}

	// A remote actor: dereference it. A miss is "no results", not an error.
	client := factory.ActivityStream().UserClient(auth.UserID)
	document, err := client.Load(query)

	if err != nil || !document.IsActor() {
		return object.Account{}, false
	}

	return mapDocumentToAccount(factory, session, document), true
}
