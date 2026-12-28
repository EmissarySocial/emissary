package mastodon

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

const (
	reactorDefaultLimit = 40 // Mastodon's documented default page size
	reactorMaxLimit     = 80 // Mastodon's documented maximum
)

// GetStatus_RebloggedBy lists the accounts that boosted a post, newest first.
// https://docs.joinmastodon.org/methods/statuses/#reblogged_by
func GetStatus_RebloggedBy(serverFactory *server.Factory) func(model.Authorization, txn.GetStatus_RebloggedBy) ([]object.Account, toot.PageInfo, error) {

	return func(auth model.Authorization, t txn.GetStatus_RebloggedBy) ([]object.Account, toot.PageInfo, error) {
		return listReactors(serverFactory, auth, t.Host, t.ID, t.MaxID, t.Limit, vocab.ActivityTypeAnnounce, "handler.mastodon.GetStatus_RebloggedBy")
	}
}

// GetStatus_FavouritedBy lists the accounts that liked a post, newest first.
// https://docs.joinmastodon.org/methods/statuses/#favourited_by
func GetStatus_FavouritedBy(serverFactory *server.Factory) func(model.Authorization, txn.GetStatus_FavouritedBy) ([]object.Account, toot.PageInfo, error) {

	return func(auth model.Authorization, t txn.GetStatus_FavouritedBy) ([]object.Account, toot.PageInfo, error) {
		return listReactors(serverFactory, auth, t.Host, t.ID, t.MaxID, t.Limit, vocab.ActivityTypeLike, "handler.mastodon.GetStatus_FavouritedBy")
	}
}

// listReactors lists the accounts that made one type of response (a like or a boost) to a post.
func listReactors(serverFactory *server.Factory, auth model.Authorization, host string, statusID string, maxID string, limit int64, responseType string, location string) ([]object.Account, toot.PageInfo, error) {

	factory, session, cancel, err := statusSession(serverFactory, host, location)

	if err != nil {
		return nil, toot.PageInfo{}, err
	}

	defer cancel()

	postURL, err := reactionTargetURL(factory, session, auth, statusID)

	if err != nil {
		return nil, toot.PageInfo{}, derp.Wrap(err, location, "Finding post", statusID)
	}

	// Responses are paged by their create date, which also serves as the cursor
	maxDate := int64(math.MaxInt64)

	if parsed, err := strconv.ParseInt(maxID, 10, 64); err == nil {
		maxDate = parsed
	}

	responses, err := factory.Response().QueryByObjectAndDate(session, postURL, responseType, maxDate, reactorLimit(limit))

	if err != nil {
		return nil, toot.PageInfo{}, derp.Wrap(err, location, "Querying responses", postURL)
	}

	actors := make([]actorRef, 0, len(responses))
	seen := make(map[string]bool, len(responses))

	for _, response := range responses {

		if response.Actor == "" || seen[response.Actor] {
			continue
		}

		seen[response.Actor] = true
		actors = append(actors, actorRef{url: response.Actor, since: time.UnixMilli(response.CreateDate)})
	}

	pageInfo := toot.PageInfo{}

	if length := len(responses); length > 0 {
		pageInfo.MaxID = strconv.FormatInt(responses[length-1].CreateDate, 10)
		pageInfo.MinID = strconv.FormatInt(responses[0].CreateDate, 10)
	}

	accounts := actorsToAccounts(factory, session, auth, actors, false)

	// A post on another server is also asked for who reacted there, since this server only knows its own users
	if maxID == "" {
		remote := fetchRemoteReactors(postURL, host, remoteListName(responseType), reactorLimit(limit), factory.ActivityStream().AllowPrivateIPs())

		for index := range remote {
			remote[index] = model.WithMastodonDefaultImages(remote[index], factory.Host())
		}

		accounts = mergeReactors(accounts, remote)
	}

	return accounts, pageInfo, nil
}

// remoteListName returns the Mastodon API list that holds one type of response.
func remoteListName(responseType string) string {

	if responseType == vocab.ActivityTypeAnnounce {
		return "reblogged_by"
	}

	return "favourited_by"
}

// mergeReactors appends the other server's accounts to the ones already known, skipping anyone
// listed twice (by their full handle, ignoring case).
func mergeReactors(known []object.Account, others []object.Account) []object.Account {

	seen := make(map[string]bool, len(known)+len(others))

	for _, account := range known {
		seen[strings.ToLower(account.Acct)] = true
	}

	for _, account := range others {

		key := strings.ToLower(account.Acct)

		if seen[key] {
			continue
		}

		seen[key] = true
		known = append(known, account)
	}

	return known
}

// reactionTargetURL returns the URL of the post behind a status ID, provided the caller may view it.
func reactionTargetURL(factory *service.Factory, session data.Session, auth model.Authorization, statusID string) (string, error) {

	stream := model.NewStream()

	if err := loadStreamByStatusID(factory, session, statusID, &stream); err == nil {

		if err := userCanStream(factory, session, &auth, &stream, "view"); err != nil {
			return "", derp.Wrap(err, "handler.mastodon.reactionTargetURL", "Viewing stream", statusID)
		}

		return stream.ActivityPubURL(), nil
	}

	// loadNewsItemURL returns the address of one of the caller's own inbox items
	loadNewsItemURL := func(newsItemID primitive.ObjectID) (string, error) {
		newsItem := model.NewNewsItem()
		if err := factory.NewsFeed().LoadByID(session, auth.UserID, newsItemID, &newsItem); err != nil {
			return "", err
		}
		return newsItem.URL, nil
	}

	return reactionFallbackURL(statusID, loadNewsItemURL)
}

// reactionFallbackURL returns the post address behind a status ID that is not a local post: an encoded
// remote post, or one of the caller's own inbox items
func reactionFallbackURL(statusID string, loadNewsItemURL func(primitive.ObjectID) (string, error)) (string, error) {

	const location = "handler.mastodon.reactionFallbackURL"

	if postURL, ok := model.DecodeRemoteStatusID(statusID); ok {
		return postURL, nil
	}

	// RULE: Any other ID is not found.  Echoing it back as an address would have this server fetch whatever URL a caller sent
	if newsItemID, err := primitive.ObjectIDFromHex(unwrapBoostID(statusID)); err == nil {
		if postURL, err := loadNewsItemURL(newsItemID); err == nil && model.IsWebURL(postURL) {
			return postURL, nil
		}
	}

	return "", derp.NotFound(location, "Status not found", statusID)
}

// reactorLimit clamps a client's page size to the range Mastodon documents.
func reactorLimit(limit int64) int {

	if limit <= 0 {
		return reactorDefaultLimit
	}

	return int(min(limit, reactorMaxLimit))
}
