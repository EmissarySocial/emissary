package mastodon

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/hannibal/collections"
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// loadUserByAccountID loads a local User by a Mastodon account ID, which may be either
// form in use: the short local hex UserID (what model.User.Toot() returns) or a full
// actor URL (what a client may still hold for a remote account, or an older cached
// value). See the comment on model.User.Toot() for why local accounts use a short ID.
func loadUserByAccountID(factory *service.Factory, session data.Session, id string) (model.User, error) {

	user := model.NewUser()

	if objectID, err := primitive.ObjectIDFromHex(id); err == nil {

		// RULE: Only "not found" moves on to the next lookup; a database failure is returned as itself
		if err := factory.User().LoadByID(session, objectID, &user); err == nil || !derp.IsNotFound(err) {
			return user, err
		}
	}

	err := factory.User().LoadByProfileURL(session, id, &user)
	return user, err
}

// localUserMiss returns nil when a local User lookup simply found no one, and the error itself
// when the lookup failed, so a database failure is never mistaken for "not a local account"
func localUserMiss(err error) error {

	if err == nil || derp.IsNotFound(err) {
		return nil
	}

	return err
}

// resolveAccountURL resolves a Mastodon account ID to the account's real,
// federatable profile URL. It accepts the ID forms Emissary hands out or might
// receive:
//
//   - a local User's hex ID          -> that User's ActivityPub URL
//   - an encoded remote ID ("u_...")  -> the actor URL packed into it (no DB lookup)
//   - a bare actor URL                -> itself (e.g. a status's embedded author)
//
// Anything else is an unknown ID and returns derp.NotFound. Used wherever a real
// URL is required (e.g. creating a Following record), not just for loading a
// local User row.
func resolveAccountURL(factory *service.Factory, session data.Session, id string) (string, error) {

	const location = "handler.mastodon_resolveAccountURL"

	// Local account?
	if user, err := loadUserByAccountID(factory, session, id); err == nil {
		return user.ActivityPubURL(), nil
	}

	// One of our encoded remote IDs? Decode it back to the actor URL with no
	// database lookup, so it stays valid however many times the actor's ascache
	// row has been recycled.
	if actorURL, ok := model.DecodeRemoteAccountID(id); ok {
		return actorURL, nil
	}

	// A bare actor URL, from a client that cached one before we started encoding IDs.
	// RULE: Only a web address can name an actor; javascript:, mailto: and the like cannot
	if model.IsWebURL(id) {
		return id, nil
	}

	return "", derp.NotFound(location, "Unrecognized account ID", id)
}

// resolveAccountID returns a stable Mastodon account ID for an actor URL: the
// local User's own hex ID for a local account (matching model.User.Toot()), or
// the URL encoded into an opaque "u_..." token for a remote one. The remote form
// is a pure function of the URL -- NOT the ascache row's _id, which is reminted
// on every refetch -- so an ID handed to a client never goes stale.
func resolveAccountID(factory *service.Factory, session data.Session, actorURL string) string {

	if user, err := loadUserByAccountID(factory, session, actorURL); err == nil {
		return user.UserID.Hex()
	}

	return model.EncodeRemoteAccountID(actorURL)
}

// actorIsBot returns TRUE for an actor that is an automated account: an Application or a Service.
func actorIsBot(document streams.Document) bool {
	return document.Type() == vocab.ActorTypeApplication || document.Type() == vocab.ActorTypeService
}

// mapDocumentToAccount maps a fetched remote actor document to a Mastodon Account, passing
// loadOptions to the follower, following and post count fetches
func mapDocumentToAccount(factory *service.Factory, session data.Session, document streams.Document, loadOptions ...any) object.Account {

	// Shared by GetAccount (by opaque ID, no handle available) and GetAccount_Lookup (by handle, which
	// overwrites the derived "acct" afterward). A timeline passes options that accept cached counts.

	const location = "handler.mastodon.mapDocumentToAccount"

	// Acct has no client-supplied value here, so derive "username@domain" from the
	// document itself, matching the Mastodon spec's format for a remote account.
	acct := document.PreferredUsername()

	if parsed, err := url.Parse(document.URL()); err == nil && parsed.Hostname() != "" {
		acct += "@" + parsed.Hostname()
	}

	// The real Account entity requires a non-null created_at (confirmed against a
	// real client's Codable model -- see the same rule applied in PersonLink.Toot()).
	// Use the actor's own "published" date when the document has one; otherwise fall
	// back to now rather than crash or lie with a zero/epoch date.
	createdAt := document.Published()

	if createdAt.IsZero() {
		createdAt = time.Now()
	}

	avatar := document.Icon().URL()
	header := document.Image().URL()

	// Best-effort follower/following/post counts: the actor document only carries
	// the collection URLs, so fetch each and read its "totalItems". A failure (a
	// server that hides these, a 404) just leaves the count at 0, which is what
	// Mastodon itself does. ascache serves repeat profile views without refetching.
	// The three fetches are independent, so run them together.
	var followersCount, followingCount, statusesCount int
	var waitGroup sync.WaitGroup

	waitGroup.Add(3)
	go func() {
		defer recoverGoroutine(location)
		defer waitGroup.Done()
		followersCount = document.Followers().LoadLink(loadOptions...).TotalItems()
	}()
	go func() {
		defer recoverGoroutine(location)
		defer waitGroup.Done()
		followingCount = document.Following().LoadLink(loadOptions...).TotalItems()
	}()
	go func() {
		defer recoverGoroutine(location)
		defer waitGroup.Done()
		statusesCount = document.Outbox().LoadLink(loadOptions...).TotalItems()
	}()
	waitGroup.Wait()

	return model.WithMastodonDefaultImages(object.Account{
		ID:             resolveAccountID(factory, session, document.ID()),
		Acct:           acct,
		Username:       document.PreferredUsername(),
		DisplayName:    document.Name(),
		Avatar:         avatar,
		AvatarStatic:   avatar,
		Header:         header,
		HeaderStatic:   header,
		URL:            document.URL(),
		Note:           document.Summary(),
		CreatedAt:      model.MastodonDate(createdAt),
		FollowersCount: followersCount,
		FollowingCount: followingCount,
		StatusesCount:  statusesCount,
		Emojis:         mapDocumentToEmojis(document),
		Fields:         mapDocumentToFields(document),
		Bot:            actorIsBot(document),
		Group:          document.Type() == vocab.ActorTypeGroup,
		Locked:         document.Get("manuallyApprovesFollowers").Bool(),
		Discoverable:   document.Get(vocab.PropertyTootDiscoverable).Bool(),
		Moved:          movedAccount(factory.Host(), document),
	}, factory.Host())
}

// movedAccount returns a placeholder for the account an actor has moved to, or nil when it has not moved
func movedAccount(host string, document streams.Document) *object.Account {

	// Built without fetching it, since apps only show its name and link

	movedTo := document.Get("movedTo").String()

	if !webURL(movedTo) {
		return nil
	}

	account := model.RemoteActorAccount(movedTo, "", "", time.Time{}, host)
	return &account
}

/*******************************************
 * Mastodon API - Account Handlers
 * https://docs.joinmastodon.org/methods/accounts/
 *******************************************/

// PostAccount implements the Mastodon "register an account" endpoint by refusing it,
// so that every new account goes through this Domain's own registration form
func PostAccount(serverFactory *server.Factory) func(model.Authorization, txn.PostAccount) (object.Token, error) {

	const location = "handler.mastodon_PostAccount"

	return func(_ model.Authorization, t txn.PostAccount) (object.Token, error) {

		// Get the Domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Token{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// RULE: Accounts are only created through the website, where the sign-up rules apply
		return object.Token{}, signupRefusal(factory.Domain().HasRegistrationForm(), factory.Host())
	}
}

// signupRefusal returns the 403 that PostAccount answers with, pointing to the website's
// registration form when this Domain has one
func signupRefusal(hasRegistrationForm bool, host string) error {

	const location = "handler.mastodon.signupRefusal"

	// RULE: A Domain without a registration form takes no new accounts at all
	if !hasRegistrationForm {
		return derp.Forbidden(location, "Signup is not allowed on this domain")
	}

	// Invite codes, email confirmation and payment are all checked by the website's form
	return derp.Forbidden(location, "Please sign up on the website: "+host+"/register")
}

// GetAccount_VerifyCredentials implements the Mastodon "verify account credentials" endpoint
func GetAccount_VerifyCredentials(serverFactory *server.Factory) func(model.Authorization, txn.GetAccount_VerifyCredentials) (object.Account, error) {

	const location = "handler.mastodon_GetAccount_VerifyCredentials"

	return func(auth model.Authorization, t txn.GetAccount_VerifyCredentials) (object.Account, error) {

		// Get the Domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Account{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Account{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Load the User
		userService := factory.User()
		user := model.NewUser()

		if err := userService.LoadByID(session, auth.UserID, &user); err != nil {
			return object.Account{}, derp.Wrap(err, location, "Unrecognized User")
		}

		// Return as a Toot
		return tootCredentialUser(factory, session, auth, &user), nil
	}
}

// PatchAccount_UpdateCredentials implements the Mastodon "update account credentials" endpoint
func PatchAccount_UpdateCredentials(serverFactory *server.Factory) func(model.Authorization, txn.PatchAccount_UpdateCredentials) (object.Account, error) {

	const location = "handler.mastodon_PatchAccount_UpdateCredentials"

	return func(auth model.Authorization, t txn.PatchAccount_UpdateCredentials) (object.Account, error) {

		// Get the Domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Account{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Account{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Load the User
		userService := factory.User()
		user := model.NewUser()

		if err := userService.LoadByID(session, auth.UserID, &user); err != nil {
			return object.Account{}, derp.Wrap(err, location, "Unrecognized User")
		}

		// RULE: change only the fields the client sent -- the app leaves out what it didn't edit
		if t.DisplayName != nil {
			user.DisplayName = *t.DisplayName
		}

		if t.Note != nil {
			user.StatusMessage = *t.Note
		}

		if t.Discoverable != nil {
			user.IsPublic = *t.Discoverable
		}

		// Profile fields replace the User's profile links, in the order the client sent them
		if t.FieldsAttributes != nil {

			fields := make(map[string]profileField, len(t.FieldsAttributes))

			for key, field := range t.FieldsAttributes {
				fields[key] = profileField{Name: field.Name, Value: field.Value}
			}

			links, err := profileLinksFromFields(user.Links, sortedProfileFields(fields))

			if err != nil {
				return object.Account{}, derp.Wrap(err, location, "Reading profile fields")
			}

			user.Links = links
		}

		if t.Avatar != nil {
			if err := saveProfileImage(factory, session, &user, t.Avatar, profileAvatar, &user.IconID); err != nil {
				return object.Account{}, derp.Wrap(err, location, "Saving avatar")
			}
		}

		if t.Header != nil {
			if err := saveProfileImage(factory, session, &user, t.Header, profileHeader, &user.ImageID); err != nil {
				return object.Account{}, derp.Wrap(err, location, "Saving header")
			}
		}

		if err := userService.Save(session, &user, "Updated via Mastodon API"); err != nil {
			return object.Account{}, derp.Wrap(err, location, "Saving user")
		}

		// Return updated JSON
		return tootCredentialUser(factory, session, auth, &user), nil
	}
}

// GetAccounts implements the Mastodon batch "get multiple accounts" endpoint
// (GET /api/v1/accounts?id[]=...). The client uses it to refresh accounts it
// already has on screen -- opening a profile reached from a post author or a
// list -- so it must return the same fully-populated Account that GetAccount
// does. An id that no longer resolves is skipped rather than failing the batch.
func GetAccounts(serverFactory *server.Factory) func(model.Authorization, txn.GetAccounts) ([]object.Account, error) {

	const location = "handler.mastodon_GetAccounts"

	return func(auth model.Authorization, t txn.GetAccounts) ([]object.Account, error) {

		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return nil, derp.Wrap(err, location, "Unrecognized Domain")
		}

		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return nil, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		result := make([]object.Account, 0, len(t.IDs))

		for _, id := range t.IDs {

			// A local account
			if user, err := loadUserByAccountID(factory, session, id); err == nil {
				result = append(result, tootUser(factory, session, auth, &user))
				continue
			}

			// A remote account: resolve + dereference, same as GetAccount.
			accountURL, err := resolveAccountURL(factory, session, id)

			if err != nil {
				continue
			}

			document, err := factory.ActivityStream().UserClient(auth.UserID).Load(accountURL)

			if err != nil {
				continue
			}

			result = append(result, mapDocumentToAccount(factory, session, document))
		}

		return result, nil
	}
}

// GetAccount implements the Mastodon "get account" endpoint
func GetAccount(serverFactory *server.Factory) func(model.Authorization, txn.GetAccount) (object.Account, error) {

	const location = "handler.mastodon_GetAccount"

	return func(auth model.Authorization, t txn.GetAccount) (object.Account, error) {

		// Get the Domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Account{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Account{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Load the User -- a local account, if there's a User row for this ID.
		user, err := loadUserByAccountID(factory, session, t.ID)

		if err == nil {
			return tootUser(factory, session, auth, &user), nil
		}

		if err := localUserMiss(err); err != nil {
			return object.Account{}, derp.Wrap(err, location, "Loading user", t.ID)
		}

		// Not local -- try resolving to a cached remote actor's real URL. This also
		// covers a stale/unresolvable ID (see resolveAccountURL), which fails here
		// with a proper error instead of being treated as a URL.
		accountURL, err := resolveAccountURL(factory, session, t.ID)

		if err != nil {
			return object.Account{}, derp.Wrap(err, location, "Unrecognized account", t.ID)
		}

		client := factory.ActivityStream().UserClient(auth.UserID)
		document, err := client.Load(accountURL)

		if err != nil {

			// A person we already know (followed, or following us) can still be shown from our own records
			if account, known := knownRemoteAccount(factory, session, auth, accountURL); known {
				return account, nil
			}

			// RULE: derp.Wrap inherits the wrapped error's status code by default, and
			// a remote origin's own failure (401, 403, 429...) is not our caller's
			// fault. Passing it through as-is would make the client think its OWN
			// bearer token is invalid. Report it as what it actually is: we could
			// not reach the remote account.
			return object.Account{}, derp.Wrap(err, location, "Loading remote account", accountURL, derp.WithBadGateway())
		}

		return mapDocumentToAccount(factory, session, document), nil
	}
}

// GetAccount_Statuses implements the Mastodon "get account statuses" endpoint
func GetAccount_Statuses(serverFactory *server.Factory) func(model.Authorization, txn.GetAccount_Statuses) ([]object.Status, toot.PageInfo, error) {

	const location = "handler.mastodon_GetAccount_Statuses"

	return func(auth model.Authorization, t txn.GetAccount_Statuses) ([]object.Status, toot.PageInfo, error) {

		// Get the Domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Load the requested User
		user, err := loadUserByAccountID(factory, session, t.ID)

		if err != nil {

			// Not a local account. If it still resolves to something real (a cached remote actor),
			// the ID is valid -- serve the actor's own outbox, or the News Feed when that fails.
			if accountURL, resolveErr := resolveAccountURL(factory, session, t.ID); resolveErr == nil {

				// A remote account's pinned posts come from its own featured collection
				if t.Pinned {
					return remoteFeaturedStatuses(factory, session, auth, accountURL)
				}

				return remoteAccountStatuses(factory, session, auth, t, accountURL)
			}

			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Unrecognized User")
		}

		// Query all posts by this user that are visible to the caller (only the pinned ones, if asked)
		criteria := queryExpressionWithCursors(t, "createDate", streamCursor(factory, session))

		if t.Pinned {
			criteria = criteria.AndEqual("isFeatured", true)
		}

		// Only posts with a hashtag, if asked (as when a client opens a featured tag)
		if tagged := strings.TrimPrefix(t.Tagged, "#"); tagged != "" {
			criteria = exp.And(criteria, service.HashtagNameCriteria(hashtagSpellings(factory, session, tagged)))
		}

		limit := pageLimit(t.Limit)

		streams, statuses, err := collectFiltered(int(limit),
			func(before int64) ([]model.Stream, error) {

				batch := criteria

				if before > 0 {
					batch = batch.AndLessThan("createDate", before)
				}

				return factory.Stream().QueryByUser(session, auth, user.UserID, batch, option.MaxRows(limit))
			},
			func(streams []model.Stream) []object.Status {
				return streamsToStatuses(factory, session, auth, streams)
			},
			statusFilter(t.ExcludeReplies, t.OnlyMedia, user.UserID.Hex()),
		)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Querying streams")
		}

		// QueryByUser filters and sorts on createDate, so the paging cursors must be
		// createDate too -- Stream.GetRank() is its "rank", which getPageInfo would use.
		pageInfo := toot.PageInfo{}

		if length := len(streams); length > 0 {
			pageInfo.MaxID = strconv.FormatInt(streams[length-1].CreateDate, 10)
			pageInfo.MinID = strconv.FormatInt(streams[0].CreateDate, 10)
		}

		return statuses, pageInfo, nil
	}
}

// remoteAccountStatuses returns one page of a remote account's recent public posts from its ActivityPub
// outbox, or from the News Feed when the outbox cannot be read or is empty
func remoteAccountStatuses(factory *service.Factory, session data.Session, auth model.Authorization, t txn.GetAccount_Statuses, accountURL string) ([]object.Status, toot.PageInfo, error) {

	// RULE: this one page is all there is, so asking for older or newer posts must not repeat it
	if hasPageCursor(t) {
		return []object.Status{}, toot.PageInfo{}, nil
	}

	client := factory.ActivityStream().UserClient(auth.UserID)
	limit := int(pageLimit(t.Limit))

	actor, err := client.Load(accountURL)

	if err != nil {
		return accountStatusesFromNewsFeed(factory, session, auth, t, accountURL)
	}

	account := mapDocumentToAccount(factory, session, actor)
	outbox := actor.Outbox().LoadLink()
	accounts := newAccountMemo()
	result := make([]object.Status, 0, limit)

	// Replies and boosts are skipped as we go, so scan a few pages' worth
	for item := range collections.RangeDocuments(outbox, collections.WithMaxDocuments(limit*3)) {

		if len(result) >= limit {
			break
		}

		if item.Type() != vocab.ActivityTypeCreate {
			continue
		}

		post := item.UnwrapActivity()

		if post.ID() == "" || post.Content() == "" && post.Attachment().IsNil() {
			continue
		}

		if t.ExcludeReplies && post.InReplyTo().ID() != "" {
			continue
		}

		// A post already in the News Feed keeps its NewsItem ID. Any other post is identified by its
		// encoded URL, which favourite and boost decode in reactToStatus.
		status := remotePostStatus(client, factory, session, auth, accounts, post, account)

		if t.OnlyMedia && len(status.MediaAttachments) == 0 {
			continue
		}

		result = append(result, status)
	}

	if len(result) == 0 {
		return accountStatusesFromNewsFeed(factory, session, auth, t, accountURL)
	}

	return result, toot.PageInfo{}, nil
}

// documentToStatus builds a Status straight from a post document, for posts that
// have no NewsItem. The ID is the encoded post URL (see model.EncodeRemoteStatusID).
func documentToStatus(document streams.Document, account object.Account) object.Status {

	url := document.URL()

	if url == "" {
		url = document.ID()
	}

	summary := document.Summary()
	tags := apiHashtags(mapDocumentToTags(document))

	status := object.Status{
		ID:               model.EncodeRemoteStatusID(document.ID()),
		URI:              document.ID(),
		URL:              url,
		CreatedAt:        model.MastodonDate(document.Published()),
		Visibility:       documentVisibility(document),
		Account:          account,
		Content:          markHashtagLinks(document.Content(), tags),
		Language:         documentLanguage(document),
		SpoilerText:      summary,
		Sensitive:        summary != "",
		MediaAttachments: mapDocumentToMediaAttachments(document),
		Tags:             tags,
		Mentions:         mentionsForDocument(document),
		Emojis:           mapDocumentToEmojis(document),
		Filtered:         labelFilterResults(document.Metadata.Labels),
	}

	// RULE: An article shows as a title, teaser and card, and its summary is never a content warning
	if isRemoteArticle(document) {
		applyRemoteArticle(&status, document)
	}

	applyDocumentCounts(&status, document)
	return status
}

// accountStatusesFromNewsFeed returns the posts that a remote account has authored
// and that this User has received. Emissary keeps no remote account's post history,
// so this is limited to what has reached the User's News Feed.
//
// RULE: NewsItem.Origin is whoever led us to the post -- its author for a PRIMARY or
// REPLY, but the booster for an ANNOUNCE. Only the first two are the account's own.
func accountStatusesFromNewsFeed(factory *service.Factory, session data.Session, auth model.Authorization, t txn.GetAccount_Statuses, accountURL string) ([]object.Status, toot.PageInfo, error) {

	const location = "handler.mastodon_accountStatusesFromNewsFeed"

	originTypes := []string{model.OriginTypePrimary}

	if !t.ExcludeReplies {
		originTypes = append(originTypes, model.OriginTypeReply)
	}

	criteria := queryExpressionByField(t, "rank").
		AndEqual("origin.url", accountURL).
		And(exp.In("origin.type", originTypes))

	newsItems, err := factory.NewsFeed().QueryByUserID(session, auth.UserID, criteria, option.SortDesc("rank"), option.MaxRows(pageLimit(t.Limit)))

	if err != nil {
		return nil, toot.PageInfo{}, derp.Wrap(err, location, "Querying news feed", accountURL)
	}

	// Paging cursors come from the full page, so filtering below can't stall the client
	pageInfo := getPageInfo(newsItems)
	statuses := newsItemsToPosts(factory, session, auth, newsItems)

	if t.OnlyMedia {
		statuses = slices.DeleteFunc(statuses, func(status object.Status) bool {
			return len(status.MediaAttachments) == 0
		})
	}

	return statuses, pageInfo, nil
}

// GetAccount_Followers implements the Mastodon "get account followers" endpoint: the caller's own
// followers, or a remote account's published list. Other local accounts' followers are not shared.
func GetAccount_Followers(serverFactory *server.Factory) func(model.Authorization, txn.GetAccount_Followers) ([]object.Account, toot.PageInfo, error) {

	const location = "handler.mastodon_GetAccount_Followers"

	return func(auth model.Authorization, t txn.GetAccount_Followers) ([]object.Account, toot.PageInfo, error) {

		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// A local account lists its own followers to its owner, and to no one else
		if user, err := loadUserByAccountID(factory, session, t.ID); err == nil {

			if user.UserID != auth.UserID {
				return []object.Account{}, toot.PageInfo{}, nil
			}

			return ownFollowers(factory, session, auth.UserID, queryExpression(t), pageLimit(t.Limit))
		}

		// A remote account lists its followers from its own collection
		accountURL, err := resolveAccountURL(factory, session, t.ID)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Unrecognized account", t.ID)
		}

		client := factory.ActivityStream().UserClient(auth.UserID)
		actor, err := client.Load(accountURL)

		if err != nil {
			return []object.Account{}, toot.PageInfo{}, nil
		}

		accounts, pageInfo := remoteAccountList(client, factory, session, actor.Followers(), t.MaxID, pageLimit(t.Limit))
		return accounts, pageInfo, nil
	}
}

// ownFollowers lists one page of the people following a local User, newest first
func ownFollowers(factory *service.Factory, session data.Session, userID primitive.ObjectID, criteria exp.Expression, limit int64) ([]object.Account, toot.PageInfo, error) {

	const location = "handler.mastodon.ownFollowers"

	followers, err := factory.Follower().QueryProfilesByUser(session, userID, criteria, limit)

	if err != nil {
		return nil, toot.PageInfo{}, derp.Wrap(err, location, "Querying followers")
	}

	result := make([]object.Account, len(followers))
	dates := make([]int64, len(followers))

	for index, follower := range followers {
		result[index] = follower.Actor.Toot(factory.Host())
		dates[index] = follower.CreateDate
	}

	return result, datePageInfo(dates, limit), nil
}

// GetAccount_Following implements the Mastodon "get account following" endpoint: the caller's own list,
// or a remote account's published list. Other local accounts' lists are not shared.
func GetAccount_Following(serverFactory *server.Factory) func(model.Authorization, txn.GetAccount_Following) ([]object.Account, toot.PageInfo, error) {

	const location = "handler.mastodon_GetAccount_Following"

	return func(auth model.Authorization, t txn.GetAccount_Following) ([]object.Account, toot.PageInfo, error) {

		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Another local account's following list is not shared
		user, userErr := loadUserByAccountID(factory, session, t.ID)

		if userErr == nil && user.UserID != auth.UserID {
			return []object.Account{}, toot.PageInfo{}, nil
		}

		// A remote account lists who it follows from its own collection
		if userErr != nil {

			accountURL, err := resolveAccountURL(factory, session, t.ID)

			if err != nil {
				return nil, toot.PageInfo{}, derp.Wrap(err, location, "Unrecognized account", t.ID)
			}

			remoteClient := factory.ActivityStream().UserClient(auth.UserID)
			actor, err := remoteClient.Load(accountURL)

			if err != nil {
				return []object.Account{}, toot.PageInfo{}, nil
			}

			accounts, pageInfo := remoteAccountList(remoteClient, factory, session, actor.Following(), t.MaxID, pageLimit(t.Limit))
			return accounts, pageInfo, nil
		}

		// The caller's own list, one page at a time, newest first
		limit := pageLimit(t.Limit)
		records, err := factory.Following().Query(session, queryExpression(t).AndEqual("userId", auth.UserID), option.SortDesc("createDate"), option.MaxRows(limit))

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Querying following")
		}

		result := make([]object.Account, 0, len(records))
		dates := make([]int64, len(records))
		client := factory.ActivityStream().UserClient(auth.UserID)

		for index, following := range records {

			dates[index] = following.CreateDate

			profileURL := following.ProfileURL
			if profileURL == "" {
				profileURL = following.URL
			}

			// Prefer a live (ascache-backed) dereference so the row carries real
			// follower/following/post counts, same as a direct GetAccount fetch.
			// Some origins are unreachable; fall back to the Following row's own
			// data rather than dropping the account from the list.
			if document, err := client.Load(profileURL); err == nil {
				result = append(result, mapDocumentToAccount(factory, session, document))
				continue
			}

			result = append(result, model.RemoteActorAccount(profileURL, following.Label, following.IconURL, time.UnixMilli(following.CreateDate), factory.Host()))
		}

		return result, datePageInfo(dates, limit), nil
	}
}

// GetAccount_Endorsements handles the real Mastodon client request shape
// (/api/v1/accounts/:id/endorsements) for accounts featured on a profile.
// Emissary does not (currently?) publish endorsements/featured accounts.
func GetAccount_Endorsements(serverFactory *server.Factory) func(model.Authorization, txn.GetAccount_Endorsements) ([]object.Account, toot.PageInfo, error) {

	return func(auth model.Authorization, t txn.GetAccount_Endorsements) ([]object.Account, toot.PageInfo, error) {
		return []object.Account{}, toot.PageInfo{}, nil
	}
}

// GetAccount_FeaturedTags implements the Mastodon "get account featured tags" endpoint
func GetAccount_FeaturedTags(serverFactory *server.Factory) func(model.Authorization, txn.GetAccount_FeaturedTags) ([]object.FeaturedTag, toot.PageInfo, error) {

	const location = "handler.mastodon.GetAccount_FeaturedTags"

	return func(auth model.Authorization, t txn.GetAccount_FeaturedTags) ([]object.FeaturedTag, toot.PageInfo, error) {

		// Get the Domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// RULE: Only local Users have profile hashtags here; remote accounts show none
		user, err := loadUserByAccountID(factory, session, t.ID)

		if err != nil {

			if err := localUserMiss(err); err != nil {
				return nil, toot.PageInfo{}, derp.Wrap(err, location, "Loading user", t.ID)
			}

			return []object.FeaturedTag{}, toot.PageInfo{}, nil
		}

		// Now featuring...
		return featuredTags(factory, session, auth, &user), toot.PageInfo{}, nil
	}
}

// PostAccount_Follow implements the Mastodon "follow account" endpoint
func PostAccount_Follow(serverFactory *server.Factory) func(model.Authorization, txn.PostAccount_Follow) (object.Relationship, error) {

	const location = "handler.mastodon_PostAccount_Follow"

	return func(auth model.Authorization, t txn.PostAccount_Follow) (object.Relationship, error) {

		// Get the Domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Create a new "Following" record
		followingService := factory.Following()
		following := model.NewFollowing()
		following.UserID = auth.UserID

		followingURL, err := resolveAccountURL(factory, session, t.ID)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Resolving account", t.ID)
		}

		following.URL = followingURL

		// Save the record and begin following the remote user.
		if err := followingService.Save(session, &following, "Created via Mastodon API"); err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Saving following")
		}

		// Return the "Following" record as a Toot. Relationship.ID must match
		// whatever Account.ID the caller already knows this account by -- echo
		// back t.ID verbatim rather than following.Toot()'s own ID (the target's
		// raw ProfileURL), so it stays consistent whether the caller used a local
		// short ID or an actor URL.
		result := following.Toot()
		result.ID = t.ID
		return result, nil
	}
}

// PostAccount_Unfollow implements the Mastodon "unfollow account" endpoint
func PostAccount_Unfollow(serverFactory *server.Factory) func(model.Authorization, txn.PostAccount_Unfollow) (object.Relationship, error) {

	const location = "handler.mastodon_PostAccount_Unfollow"

	return func(auth model.Authorization, t txn.PostAccount_Unfollow) (object.Relationship, error) {

		// Get the Domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Load the "Following" record
		followingService := factory.Following()
		following := model.NewFollowing()

		followingURL, err := resolveAccountURL(factory, session, t.ID)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Resolving account", t.ID)
		}

		if err := followingService.LoadByURL(session, auth.UserID, followingURL, &following); err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Loading following")
		}

		// Delete the "Following" record
		if err := followingService.Delete(session, &following, "Deleted by Mastodon API"); err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Deleting following")
		}

		// See the comment in PostAccount_Follow -- Relationship.ID echoes t.ID.
		result := following.Toot()
		result.ID = t.ID
		return result, nil
	}
}

// buildRelationship describes the caller's relationship to one account: who follows whom, and
// any block, mute, server block, or private note
func buildRelationship(factory *service.Factory, session data.Session, auth model.Authorization, id string) object.Relationship {

	// The ID is always the one the client used, never the resolved actor URL --
	// the client matches responses to accounts on screen by it
	relationship := object.Relationship{
		ID:        id,
		Languages: []string{},
	}

	accountURL, err := resolveAccountURL(factory, session, id)

	if err != nil {
		return relationship
	}

	// "following": a Following record for the resolved actor URL.
	following := model.NewFollowing()

	if err := factory.Following().LoadByURL(session, auth.UserID, accountURL, &following); err == nil {
		relationship.Following = true
		relationship.Note = following.Notes

		// RULE: Emissary always imports boosts from a followed account; there's no setting to hide them
		relationship.ShowingReblogs = true
	}

	// "followed_by": an active Follower record on the caller's own account for that actor.
	follower := model.NewFollower()

	if err := factory.Follower().LoadByActor(session, auth.UserID, accountURL, &follower); err == nil && follower.StateID == model.FollowerStateActive {
		relationship.FollowedBy = true
	}

	// "blocking"/"muting": an ACTOR Rule keyed by the resolved actor URL, matching how
	// PostAccount_Block / PostAccount_Mute store it (never the client-facing ID itself).
	rule := model.NewRule()

	if err := factory.Rule().LoadByMatchKey(session, auth.UserID, model.RuleTypeActor, accountURL, &rule); err == nil {
		switch rule.Action {
		case model.RuleActionBlock:
			relationship.Blocking = true
		case model.RuleActionMute:
			relationship.Muting = true
		}
	}

	// "domain_blocking": one of the caller's own DOMAIN blocks covers the account's server
	if domainRules, err := factory.Rule().QueryByMatchKeys(session, auth.UserID, model.DomainMatchKeys(accountURL)); err == nil {
		relationship.DomainBlocking = isDomainBlocked(domainRules, auth.UserID, time.Now().Unix())
	}

	// Relationship status: it's complicated
	return relationship
}

// isDomainBlocked returns TRUE if one of the User's own unexpired DOMAIN Rules is a BLOCK
func isDomainBlocked(rules []model.RuleSummary, userID primitive.ObjectID, now int64) bool {

	for _, rule := range rules {

		// RULE: Only the User's own blocks count; server-wide ones are the admin's, not the User's
		if rule.UserID != userID {
			continue
		}

		// RULE: Expired Rules are inert
		if rule.ExpireDate > 0 && rule.ExpireDate < now {
			continue
		}

		if rule.Type == model.RuleTypeDomain && rule.Action == model.RuleActionBlock {
			return true
		}
	}

	// Nope, all clear
	return false
}

// PostAccount_Block implements the Mastodon "block account" endpoint
func PostAccount_Block(serverFactory *server.Factory) func(model.Authorization, txn.PostAccount_Block) (object.Relationship, error) {

	const location = "handler.mastodon_PostAccount_Block"

	return func(auth model.Authorization, t txn.PostAccount_Block) (object.Relationship, error) {

		// Get the Domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// RULE: t.ID is our own encoded account ID, not the actor's real address -- see
		// PostAccount_Mute for why Rule.Trigger needs the resolved one.
		accountURL, err := resolveAccountURL(factory, session, t.ID)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Unrecognized Account", t.ID)
		}

		// Create a new Rule record
		// RULE: A Mastodon "block" is a BLOCK, not NewRule()'s MUTE default
		ruleService := factory.Rule()
		rule := model.NewRule()
		rule.UserID = auth.UserID
		rule.Type = model.RuleTypeActor
		rule.Action = model.RuleActionBlock
		rule.Trigger = accountURL

		if err := ruleService.Save(session, &rule, "Created via Mastodon API"); err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Saving rule")
		}

		// RULE: rule.Toot()'s ID is the resolved actor URL, not the ID the client sent
		relationship := rule.Toot()
		relationship.ID = t.ID
		return relationship, nil
	}
}

// PostAccount_Unblock implements the Mastodon "unblock account" endpoint
func PostAccount_Unblock(serverFactory *server.Factory) func(model.Authorization, txn.PostAccount_Unblock) (object.Relationship, error) {

	const location = "handler.mastodon_PostAccount_Unblock"

	return func(auth model.Authorization, t txn.PostAccount_Unblock) (object.Relationship, error) {

		// Get the Domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// RULE: LoadByMatchKey re-derives the same key Save computed, so it needs the same
		// resolved actor address Save used -- not the raw client-facing t.ID (see PostAccount_Mute).
		accountURL, err := resolveAccountURL(factory, session, t.ID)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Unrecognized Account", t.ID)
		}

		// Locate the rule record
		ruleService := factory.Rule()
		rule := model.NewRule()

		if err := ruleService.LoadByMatchKey(session, auth.UserID, model.RuleTypeActor, accountURL, &rule); err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Loading rule")
		}

		// Delete the rule record
		if err := ruleService.Delete(session, &rule, "Deleted by Mastodon API"); err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Deleting rule")
		}

		// RULE: Delete doesn't mark this struct deleted, and its ID is still the actor URL
		relationship := rule.Toot()
		relationship.ID = t.ID
		relationship.Blocking = false
		relationship.Muting = false
		return relationship, nil
	}
}

// PostAccount_Mute implements the Mastodon "mute account" endpoint
func PostAccount_Mute(serverFactory *server.Factory) func(model.Authorization, txn.PostAccount_Mute) (object.Relationship, error) {

	const location = "handler.mastodon_PostAccount_Mute"

	return func(auth model.Authorization, t txn.PostAccount_Mute) (object.Relationship, error) {

		// Get the Domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// RULE: t.ID is our own encoded account ID (or a local hex UserID), never the actor's
		// real address -- Rule.Trigger needs the latter, or Rule.Save's resolution step fails
		// to find any actor to mute (see resolveAccountURL's own callers for the same pattern).
		accountURL, err := resolveAccountURL(factory, session, t.ID)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Unrecognized Account", t.ID)
		}

		// Create a new Rule record
		ruleService := factory.Rule()
		rule := model.NewRule()
		rule.UserID = auth.UserID
		rule.Type = model.RuleTypeActor
		rule.Trigger = accountURL

		if err := ruleService.Save(session, &rule, "Created via Mastodon API"); err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Saving rule")
		}

		// RULE: rule.Toot()'s ID is the resolved actor URL, not the ID the client sent
		relationship := rule.Toot()
		relationship.ID = t.ID
		return relationship, nil
	}
}

// PostAccount_Unmute implements the Mastodon "unmute account" endpoint
func PostAccount_Unmute(serverFactory *server.Factory) func(model.Authorization, txn.PostAccount_Unmute) (object.Relationship, error) {

	const location = "handler.mastodon_PostAccount_Unmute"

	return func(auth model.Authorization, t txn.PostAccount_Unmute) (object.Relationship, error) {

		// Get the Domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// RULE: LoadByMatchKey re-derives the same key Save computed, so it needs the same
		// resolved actor address Save used -- not the raw client-facing t.ID (see PostAccount_Mute).
		accountURL, err := resolveAccountURL(factory, session, t.ID)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Unrecognized Account", t.ID)
		}

		// Locate the rule record
		ruleService := factory.Rule()
		rule := model.NewRule()

		if err := ruleService.LoadByMatchKey(session, auth.UserID, model.RuleTypeActor, accountURL, &rule); err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Loading rule")
		}

		// Delete the rule record
		if err := ruleService.Delete(session, &rule, "Deleted by Mastodon API"); err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Deleting rule")
		}

		// RULE: Delete doesn't mark this struct deleted, and its ID is still the actor URL
		relationship := rule.Toot()
		relationship.ID = t.ID
		relationship.Blocking = false
		relationship.Muting = false
		return relationship, nil
	}
}

// PostAccount_Pin is the Mastodon "feature account on profile" endpoint, which Emissary does not have
func PostAccount_Pin(serverFactory *server.Factory) func(model.Authorization, txn.PostAccount_Pin) (object.Relationship, error) {

	const location = "handler.mastodon_PostAccount_Pin"

	return func(auth model.Authorization, t txn.PostAccount_Pin) (object.Relationship, error) {
		return object.Relationship{}, errNotSupported(location, "Featured accounts")
	}
}

// PostAccount_Unpin is the Mastodon "unfeature account" endpoint, which Emissary does not have
func PostAccount_Unpin(serverFactory *server.Factory) func(model.Authorization, txn.PostAccount_Unpin) (object.Relationship, error) {

	const location = "handler.mastodon_PostAccount_Unpin"

	return func(auth model.Authorization, t txn.PostAccount_Unpin) (object.Relationship, error) {
		return object.Relationship{}, errNotSupported(location, "Featured accounts")
	}
}

// PostAccount_Note is the Mastodon "set private note" endpoint. It saves the note on the caller's
// Following record for the account, and returns the relationship.
func PostAccount_Note(serverFactory *server.Factory) func(model.Authorization, txn.PostAccount_Note) (object.Relationship, error) {

	const location = "handler.mastodon_PostAccount_Note"

	return func(auth model.Authorization, t txn.PostAccount_Note) (object.Relationship, error) {

		factory, session, cancel, err := statusSession(serverFactory, t.Host, location)

		if err != nil {
			return object.Relationship{}, err
		}

		defer cancel()

		accountURL, err := resolveAccountURL(factory, session, t.ID)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Unrecognized Account", t.ID)
		}

		// RULE: Emissary stores this note on the caller's Following record (its `Notes` field), so
		// it can only be kept for an account the caller follows.
		following := model.NewFollowing()

		if err := factory.Following().LoadByURL(session, auth.UserID, accountURL, &following); err != nil {

			if derp.IsNotFound(err) {
				return object.Relationship{}, derp.BadRequest(location, "Notes can only be added to accounts you follow", t.ID)
			}

			return object.Relationship{}, derp.Wrap(err, location, "Loading following", t.ID)
		}

		following.Notes = t.Comment

		if err := factory.Following().Save(session, &following, "Note updated via Mastodon API"); err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Saving following", t.ID)
		}

		return buildRelationship(factory, session, auth, t.ID), nil
	}
}

// GetAccount_Relationships implements the Mastodon "check relationships" endpoint.
// The client calls this for every account it shows -- profile screens, follow
// buttons -- and expects a JSON array, so a derp.NotImplemented here breaks those
// screens. buildRelationship answers "following" and the note from a Following
// record, "followed_by" from a Follower record, and "blocking", "muting" and "domain_blocking"
// from Rules; the flags it does not set are reported false.
func GetAccount_Relationships(serverFactory *server.Factory) func(model.Authorization, txn.GetAccount_Relationships) ([]object.Relationship, error) {

	const location = "handler.mastodon_GetAccount_Relationships"

	return func(auth model.Authorization, t txn.GetAccount_Relationships) ([]object.Relationship, error) {

		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return nil, derp.Wrap(err, location, "Unrecognized Domain")
		}

		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return nil, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		result := make([]object.Relationship, 0, len(t.IDs))

		for _, id := range t.IDs {
			result = append(result, buildRelationship(factory, session, auth, id))
		}

		return result, nil
	}
}

// GetAccount_FamiliarFollowers is the Mastodon "get familiar followers" endpoint, which Emissary does not implement
func GetAccount_FamiliarFollowers(serverFactory *server.Factory) func(model.Authorization, txn.GetAccount_FamiliarFollowers) (object.FamiliarFollowers, error) {

	return func(auth model.Authorization, t txn.GetAccount_FamiliarFollowers) (object.FamiliarFollowers, error) {

		// Emissary cannot say which of the caller's follows also follow another account, so an
		// honest empty result is the correct answer for any t.IDs, rather than derp.NotImplemented.
		return object.FamiliarFollowers{}, nil
	}
}

// https://docs.joinmastodon.org/methods/accounts/#search
const (
	accountSearchDefaultLimit = 40 // Mastodon's documented default page size
	accountSearchMaxLimit     = 80 // Mastodon's documented maximum
)

// https://docs.joinmastodon.org/methods/accounts/#search
//
// A type-ahead: prefix-matches local usernames, or the caller's own Following with following=true.
func GetAccount_Search(serverFactory *server.Factory) func(model.Authorization, txn.GetAccount_Search) ([]object.Account, toot.PageInfo, error) {

	const location = "handler.mastodon_GetAccount_Search"

	return func(auth model.Authorization, t txn.GetAccount_Search) ([]object.Account, toot.PageInfo, error) {

		factory, session, cancel, err := statusSession(serverFactory, t.Host, location)

		if err != nil {
			return nil, toot.PageInfo{}, err
		}

		defer cancel()

		accounts, err := searchAccounts(factory, session, auth, t.Host, t.Q, t.Following, int64(t.Limit), t.Offset)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Searching accounts", t.Q)
		}

		return accounts, toot.PageInfo{}, nil
	}
}

// accountSearchQuery returns the account search text without surrounding spaces or a leading "@"
func accountSearchQuery(q string) string {

	// Spaces come off first, so " @ann" loses its "@" too
	return strings.TrimPrefix(strings.TrimSpace(q), "@")
}

// searchAccounts is the shared implementation behind GetAccount_Search and GetSearch: prefix
// matches first, then the exact-handle/URL fallback (resolveOneAccount) fills any remaining room.
func searchAccounts(factory *service.Factory, session data.Session, auth model.Authorization, host string, q string, following bool, limit int64, offset int) ([]object.Account, error) {

	query := accountSearchQuery(q)

	if query == "" {
		return []object.Account{}, nil
	}

	if limit <= 0 {
		limit = accountSearchDefaultLimit
	}

	limit = min(limit, accountSearchMaxLimit)
	offset = max(offset, 0)

	// RULE: The offset is the client's to choose, so bound it before it sizes a query
	if offset > searchMaxOffset {
		return []object.Account{}, nil
	}

	var accounts []object.Account
	var err error

	if following {
		accounts, err = searchFollowedAccounts(factory, session, auth, query)
	} else {
		accounts, err = searchLocalAccounts(factory, session, auth, query, int(limit)+offset)
	}

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.searchAccounts", "Querying accounts", query)
	}

	if int64(len(accounts)) < limit+int64(offset) {
		if account, found := resolveOneAccount(factory, session, auth, host, query); found && !accountsContainID(accounts, account.ID) {
			accounts = append(accounts, account)
		}
	}

	if offset >= len(accounts) {
		return []object.Account{}, nil
	}

	accounts = accounts[offset:]

	if int64(len(accounts)) > limit {
		accounts = accounts[:limit]
	}

	return accounts, nil
}

// searchLocalAccounts prefix-matches public local usernames against the query, newest first.
func searchLocalAccounts(factory *service.Factory, session data.Session, auth model.Authorization, query string, limit int) ([]object.Account, error) {

	criteria := exp.BeginsWith("username", query).AndEqual("isPublic", true)
	users, err := factory.User().Query(session, criteria, option.MaxRows(int64(limit)), option.CaseSensitive(false))

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.searchLocalAccounts", "Querying users", query)
	}

	accounts := make([]object.Account, len(users))

	for index := range users {
		accounts[index] = tootUser(factory, session, auth, &users[index])
	}

	return accounts, nil
}

// searchFollowedAccounts prefix-matches the caller's own Following records by username or label
// -- the accounts Mastodon's `following=true` scopes this search to.
func searchFollowedAccounts(factory *service.Factory, session data.Session, auth model.Authorization, query string) ([]object.Account, error) {

	// RULE: Following.Username is stored WITH a leading "@" (per PersonLink's own convention --
	// see model/personLink.go), so a bare-query prefix match must also try "@"+query, or every
	// followed account misses (BeginsWith("@gargron", "gargron") is false).
	criteria := exp.Or(
		exp.BeginsWith("username", query),
		exp.BeginsWith("username", "@"+query),
		exp.BeginsWith("label", query),
	)

	followings, err := factory.Following().Query(session, exp.Equal("userId", auth.UserID).And(criteria), option.CaseSensitive(false))

	if err != nil {
		return nil, derp.Wrap(err, "handler.mastodon.searchFollowedAccounts", "Querying followings", query)
	}

	accounts := make([]object.Account, len(followings))

	for index, following := range followings {

		person := model.PersonLink{
			Name:       following.Label,
			Username:   following.Username,
			ProfileURL: following.ProfileURL,
			IconURL:    following.IconURL,
		}

		accounts[index] = person.Toot(factory.Host())
	}

	return accounts, nil
}

// accountsContainID returns TRUE if any of the given accounts already has this ID.
func accountsContainID(accounts []object.Account, id string) bool {
	return slices.ContainsFunc(accounts, func(account object.Account) bool {
		return account.ID == id
	})
}

// https://docs.joinmastodon.org/methods/accounts/#lookup
func GetAccount_Lookup(serverFactory *server.Factory) func(model.Authorization, txn.GetAccount_Lookup) (object.Account, error) {

	const location = "handler.mastodon_GetAccount_Lookup"

	return func(auth model.Authorization, t txn.GetAccount_Lookup) (object.Account, error) {

		// Get the factory for this domain
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Account{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Account{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// RULE: A bare username names a local User, as Mastodon reads it, so it is never fetched
		if username, isLocal := localLookupUsername(t.Acct); isLocal {

			user := model.NewUser()

			if err := factory.User().LoadByUsername(session, username, &user); err != nil {
				return object.Account{}, derp.Wrap(err, location, "Loading user", t.Acct)
			}

			return tootUser(factory, session, auth, &user), nil
		}

		// Load the Account as an ActivityStream
		client := factory.ActivityStream().UserClient(auth.UserID)
		document, err := client.Load(t.Acct)

		if err != nil {
			// See the matching comment in GetAccount: don't let a remote origin's own
			// status code read to the client as its own bearer token being invalid.
			return object.Account{}, derp.Wrap(err, location, "Loading document", derp.WithBadGateway())
		}

		// RULE: Only an actor is an account; a post or a collection at that address is not
		if !document.IsActor() {
			return object.Account{}, derp.NotFound(location, "Account not found", t.Acct)
		}

		// Map the ActivityStream to a Mastodon Account. The caller already told us
		// the exact handle they looked up, which is more authoritative than the
		// "username@host" mapDocumentToAccount would otherwise derive from the
		// document -- so it wins here.
		result := mapDocumentToAccount(factory, session, document)
		result.Acct = t.Acct

		// Success.
		return result, nil
	}
}

// localLookupUsername returns the username in a lookup that names a local User, with no domain and no URL
func localLookupUsername(acct string) (string, bool) {

	username := strings.TrimPrefix(strings.TrimSpace(acct), "@")

	if username == "" || strings.ContainsAny(username, "@:/") {
		return "", false
	}

	return username, true
}

// removeFollower sends an ActivityPub follower its Reject, then deletes the Follower record
func removeFollower(follower *model.Follower, sendReject func() error, deleteFollower func() error) error {

	const location = "handler.mastodon.removeFollower"

	// RULE: Reject before deleting. A failed Reject keeps the Follower, so a retry can send it again.
	if follower.Method == model.FollowerMethodActivityPub {
		if err := sendReject(); err != nil {
			return derp.Wrap(err, location, "Sending Reject")
		}
	}

	if err := deleteFollower(); err != nil {
		return derp.Wrap(err, location, "Deleting follower")
	}

	// Don't let the door hit you
	return nil
}

// PostAccount_RemoveFromFollowers stops an account following the User, and sends its server a Reject
// https://docs.joinmastodon.org/methods/accounts/#remove_from_followers
func PostAccount_RemoveFromFollowers(serverFactory *server.Factory) func(model.Authorization, txn.PostAccount_RemoveFromFollowers) (object.Relationship, error) {

	// Removing someone who is not a follower counts as done

	const location = "handler.mastodon.PostAccount_RemoveFromFollowers"

	return func(auth model.Authorization, t txn.PostAccount_RemoveFromFollowers) (object.Relationship, error) {

		factory, session, cancel, err := statusSession(serverFactory, t.Host, location)

		if err != nil {
			return object.Relationship{}, err
		}

		defer cancel()

		accountURL, err := resolveAccountURL(factory, session, t.ID)

		if err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Unrecognized account", t.ID, derp.WithNotFound())
		}

		followerService := factory.Follower()
		follower := model.NewFollower()

		if err := followerService.LoadByActor(session, auth.UserID, accountURL, &follower); err != nil {

			if derp.IsNotFound(err) {
				return buildRelationship(factory, session, auth, t.ID), nil
			}

			return object.Relationship{}, derp.Wrap(err, location, "Loading follower", accountURL)
		}

		// RULE: Only a follower of the User themself, not of one of their Streams
		if follower.ParentType != model.FollowerTypeUser {
			return buildRelationship(factory, session, auth, t.ID), nil
		}

		// Tell the follower's server, which otherwise still thinks the follow stands
		sendReject := func() error {

			user := model.NewUser()

			if err := factory.User().LoadByID(session, auth.UserID, &user); err != nil {
				return derp.Wrap(err, location, "Loading user")
			}

			rejectID := followerService.ActivityPubID(&follower) + "#reject"
			return factory.Outbox2().SendRejectFollow(session, user.ActivityPubURL(), rejectID, accountURL)
		}

		deleteFollower := func() error {
			return followerService.Delete(session, &follower, "Removed via Mastodon API")
		}

		if err := removeFollower(&follower, sendReject, deleteFollower); err != nil {
			return object.Relationship{}, derp.Wrap(err, location, "Removing follower", accountURL)
		}

		return buildRelationship(factory, session, auth, t.ID), nil
	}
}
