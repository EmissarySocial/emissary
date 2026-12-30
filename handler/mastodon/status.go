package mastodon

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/service/translator"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/rivo/uniseg"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// https://docs.joinmastodon.org/methods/statuses/#create
func PostStatus(serverFactory *server.Factory) func(model.Authorization, txn.PostStatus) (object.Status, error) {

	const location = "handler.mastodon_PostStatus"
	return func(authorization model.Authorization, transaction txn.PostStatus) (object.Status, error) {

		// RULE: Emissary has no job that publishes a post later, so a scheduled post is refused
		// rather than published at once. Checked first, so nothing is saved.
		if strings.TrimSpace(transaction.ScheduledAt) != "" {
			return object.Status{}, derp.BadRequest(location, "Scheduled posts are not supported on this server yet", transaction.ScheduledAt, derp.WithCode(http.StatusUnprocessableEntity))
		}

		// RULE: Emissary has no polls, so a post with one is refused rather than published without it
		if len(transaction.Poll.Options) > 0 {
			return object.Status{}, errPollsNotSupported(location)
		}

		// RULE: A post longer than the limit this server advertises is refused, as Mastodon refuses it
		if err := checkStatusLength(transaction.Status, transaction.SpoilerText, location); err != nil {
			return object.Status{}, err
		}

		// Get the factory for this domain
		factory, err := serverFactory.ByHostname(transaction.Host)

		if err != nil {
			return object.Status{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Status{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Load the user from the database
		userSerivce := factory.User()
		user := model.NewUser()

		if err := userSerivce.LoadByID(session, authorization.UserID, &user); err != nil {
			return object.Status{}, derp.Wrap(err, location, "Loading user")
		}

		// RULE: Public posts become Streams that anyone can read. A direct message is addressed only to the
		// people it mentions. Anything else is refused, so a restricted post is never published to everyone.
		switch transaction.Visibility {

		case "", "public":
			// Continue below with the public Stream

		case "direct":
			return postDirectStatus(factory, session, authorization, &user, transaction)

		default:
			return object.Status{}, derp.BadRequest(location, "Emissary can only post public or direct statuses through this API", transaction.Visibility)
		}

		// Create the stream for the new mastodon "Status"
		stream := model.NewStream()
		stream.TemplateID = factory.Template().OutboxTemplateID(user.OutboxTemplate, vocab.ObjectTypeNote)
		stream.ParentID = authorization.UserID
		stream.AttributedTo = user.PersonLink()
		stream.SocialRole = vocab.ObjectTypeNote
		// RULE: InReplyTo's schema requires a real URI (Format: "uri"). transaction.InReplyToID
		// is whatever GetStatus handed this client back as an "id" -- a NewsItem's hex ID, a
		// p_-encoded remote URL, or a Stream's hex ID -- none of which validates as a URI on
		// their own; resolveStatusURL converts it back to the post's actual URL first.
		stream.InReplyTo = resolveStatusURL(factory, session, authorization, transaction.InReplyToID)
		applyContentWarning(&stream, transaction.SpoilerText, transaction.Sensitive)

		// Add the content into the stream. Clients post plain text, which the TEXT format keeps as the source.
		contentService := factory.Content()
		stream.Content = contentService.New(model.ContentFormatText, transaction.Status)

		// RULE: Attach the media first, so that the Create which the outbox task sends carries it.
		// Refused media also stops here, before anything is saved.
		if len(transaction.MediaIDs) > 0 {
			if err := setStatusMedia(factory, session, authorization, &stream, transaction.MediaIDs); err != nil {
				return object.Status{}, derp.Wrap(err, location, "Attaching media")
			}
		}

		// Save the Stream into its published state, which is what sends it to followers
		if err := factory.Stream().Publish(session, &user, &stream, "published", false); err != nil {
			return object.Status{}, derp.Wrap(err, location, "Publishing stream")
		}

		indexStatus(factory, session, &stream)

		status := tootStream(factory, session, &stream)
		return status, nil
	}
}

// indexStatus queues the search index task for a Stream, as the web pipeline's search-index step does.
func indexStatus(factory *service.Factory, session data.Session, stream *model.Stream) {
	factory.SearchResult().QueueIndexStream(session, stream.StreamID)
}

// https://docs.joinmastodon.org/methods/statuses/#get
//
// t.ID may be an encoded remote URL, a NewsItem's hex ID, or a Stream permalink URL;
// each shape is tried in turn.
func GetStatus(serverFactory *server.Factory) func(model.Authorization, txn.GetStatus) (object.Status, error) {

	const location = "handler.mastodon_GetStatus"

	return func(authorization model.Authorization, t txn.GetStatus) (object.Status, error) {

		// RULE: Mastodon serves public statuses without a token, so an anonymous caller is
		// handled apart from the signed-in paths, which reach other servers and the caller's feed.
		if authorization.NotAuthenticated() {
			return getPublicStatus(serverFactory, t.Host, t.ID, location)
		}

		if postURL, ok := model.DecodeRemoteStatusID(t.ID); ok {
			return getRemoteStatus(serverFactory, authorization, t.Host, postURL, location)
		}

		// A boost wrapper's ID ("b" + NewsItemID) answers with the boosted post
		if localID, err := primitive.ObjectIDFromHex(unwrapBoostID(t.ID)); err == nil {
			return getLocalStatus(serverFactory, authorization, t.Host, localID, location)
		}

		return getStatusByStreamURL(serverFactory, authorization, t.ID, location)
	}
}

// getPublicStatus answers an anonymous caller, as Mastodon does for a public status.
//
// RULE: Only a published local Stream, named by its own ID, is served. An encoded remote URL or a
// permalink would make this server fetch or look up what the caller names, and a Stream that is
// missing, unpublished, or not viewable answers "not found" so its existence is not revealed.
func getPublicStatus(serverFactory *server.Factory, host string, id string, location string) (object.Status, error) {

	factory, session, cancel, err := statusSession(serverFactory, host, location)

	if err != nil {
		return object.Status{}, err
	}

	defer cancel()

	stream := model.NewStream()

	if err := loadPublicStream(factory, session, id, &stream, location); err != nil {
		return object.Status{}, err
	}

	return tootStream(factory, session, &stream), nil
}

// loadPublicStream loads the Stream that an anonymous caller names by its own ID, or answers
// "not found" when it is not a Stream ID, does not exist, is not in the outbox, or may not be viewed.
func loadPublicStream(factory *service.Factory, session data.Session, id string, stream *model.Stream, location string) error {

	streamID, err := primitive.ObjectIDFromHex(id)

	if err != nil {
		return derp.NotFound(location, "Status not found", id)
	}

	if err := factory.Stream().LoadByID(session, streamID, stream); err != nil {

		if derp.IsNotFound(err) {
			return derp.NotFound(location, "Status not found", id)
		}

		return derp.Wrap(err, location, "Loading stream", id)
	}

	if !stream.IsPublished() {
		return derp.NotFound(location, "Status not found", id)
	}

	anonymous := model.NewAuthorization()

	if err := userCanStream(factory, session, &anonymous, stream, "view"); err != nil {

		if derp.IsForbidden(err) {
			return derp.NotFound(location, "Status not found", id)
		}

		return derp.Wrap(err, location, "Viewing stream", id)
	}

	return nil
}

// getRemoteStatus resolves a status reached some other way than the feed (a profile's
// posts, a hashtag timeline, a notification) -- its ID is the post's own URL, encoded
// per model.DecodeRemoteStatusID.
func getRemoteStatus(serverFactory *server.Factory, authorization model.Authorization, host string, postURL string, location string) (object.Status, error) {

	factory, session, cancel, err := statusSession(serverFactory, host, location)

	if err != nil {
		return object.Status{}, err
	}

	defer cancel()

	return statusForPostURL(factory, session, authorization, postURL, location)
}

// getLocalStatus resolves a status by a local ID -- a NewsItem in the caller's feed
// (a timeline post) or, failing that, a Stream they own or may view directly.
func getLocalStatus(serverFactory *server.Factory, authorization model.Authorization, host string, id primitive.ObjectID, location string) (object.Status, error) {

	factory, session, cancel, err := statusSession(serverFactory, host, location)

	if err != nil {
		return object.Status{}, err
	}

	defer cancel()

	newsItem := model.NewNewsItem()

	if err := factory.NewsFeed().LoadByID(session, authorization.UserID, id, &newsItem); err == nil {
		return reloadedStatus(factory, session, authorization, newsItem.NewsItemID, location)
	}

	stream := model.NewStream()

	if err := factory.Stream().LoadByID(session, id, &stream); err != nil {
		return object.Status{}, derp.Wrap(err, location, "Loading stream", id)
	}

	if err := userCanStream(factory, session, &authorization, &stream, "view"); err != nil {
		return object.Status{}, derp.Wrap(err, location, "Viewing stream")
	}

	return reactedStatus(factory, session, authorization, &stream), nil
}

// getStatusByStreamURL resolves a status from its Stream's own canonical URL -- the
// shape GetStatus originally expected in every case.
func getStatusByStreamURL(serverFactory *server.Factory, authorization model.Authorization, streamURL string, location string) (object.Status, error) {

	factory, _, stream, err := getStreamFromURL(serverFactory, streamURL)

	if err != nil {
		return object.Status{}, derp.Wrap(err, location, "Loading stream")
	}

	session, cancel, err := factory.Session(time.Minute)

	if err != nil {
		return object.Status{}, derp.Wrap(err, location, "Creating session")
	}

	defer cancel()

	if err := userCanStream(factory, session, &authorization, &stream, "view"); err != nil {
		return object.Status{}, derp.Wrap(err, location, "Viewing stream")
	}

	return reactedStatus(factory, session, authorization, &stream), nil
}

// resolveStatusURL converts a status ID this API handed out -- a NewsItem's hex ID, an
// encoded remote URL, or a Stream's hex ID -- back into that post's own URL. An ID this
// can't resolve is returned as-is, on the assumption it was already a URL.
func resolveStatusURL(factory *service.Factory, session data.Session, authorization model.Authorization, id string) string {

	if id == "" {
		return ""
	}

	if postURL, ok := model.DecodeRemoteStatusID(id); ok {
		return postURL
	}

	localID, err := primitive.ObjectIDFromHex(unwrapBoostID(id))

	if err != nil {
		return id
	}

	newsItem := model.NewNewsItem()

	if err := factory.NewsFeed().LoadByID(session, authorization.UserID, localID, &newsItem); err == nil {
		return newsItem.URL
	}

	stream := model.NewStream()

	if err := factory.Stream().LoadByID(session, localID, &stream); err == nil {
		return stream.ActivityPubURL()
	}

	return id
}

// statusSession resolves the Domain factory for the request's Host and opens a
// session, for GetStatus's ID-based resolution paths (t.Host-scoped, unlike
// getStreamFromURL which derives the domain from the URL itself).
func statusSession(serverFactory *server.Factory, host string, location string) (*service.Factory, data.Session, context.CancelFunc, error) {

	factory, err := serverFactory.ByHostname(host)

	if err != nil {
		return nil, nil, nil, derp.Wrap(err, location, "Unrecognized Domain")
	}

	session, cancel, err := factory.Session(time.Minute)

	if err != nil {
		return nil, nil, nil, derp.Wrap(err, location, "Creating session")
	}

	return factory, session, cancel, nil
}

// https://docs.joinmastodon.org/methods/statuses/#delete
func DeleteStatus(serverFactory *server.Factory) func(model.Authorization, txn.DeleteStatus) (object.Status, error) {

	const location = "handler.mastodon_DeleteStatus"

	return func(authorization model.Authorization, transaction txn.DeleteStatus) (object.Status, error) {

		// RULE: transaction.ID may be a Stream's hex ID or an older permalink URL, so resolve
		// the domain from transaction.Host rather than parsing it as a URL.
		factory, session, cancel, err := statusSession(serverFactory, transaction.Host, location)

		if err != nil {
			return object.Status{}, err
		}

		defer cancel()

		stream := model.NewStream()

		if err := loadStreamByStatusID(factory, session, transaction.ID, &stream); err != nil {
			return object.Status{}, derp.Wrap(err, location, "Loading stream", transaction.ID)
		}

		// Validate that this user is allowed to delete this Stream.  Deleting is for
		// the author or a domain owner (see userOwnsStream).
		if err := userOwnsStream(&authorization, &stream); err != nil {
			return object.Status{}, derp.Wrap(err, location, "Deleting stream")
		}

		// RULE: the real Mastodon API returns the deleted Status itself (its client uses this
		// to offer "delete & redraft" -- restoring the text into a new compose box), not an
		// empty object. Build it before Delete removes the Stream's attachments.
		status := tootStream(factory, session, &stream)
		streamURL := stream.URL

		if err := factory.Stream().Delete(session, &stream, "Deleted via Mastodon API"); err != nil {
			return object.Status{}, derp.Wrap(err, location, "Deleting stream")
		}

		if err := factory.SearchResult().DeleteByURL(session, streamURL); err != nil {
			derp.Report(derp.Wrap(err, location, "Removing from search index", streamURL))
		}

		return status, nil
	}
}

// https://docs.joinmastodon.org/methods/statuses/#translate
func PostStatus_Translate(serverFactory *server.Factory) func(model.Authorization, txn.PostStatus_Translate) (object.Translation, error) {

	const location = "handler.mastodon.PostStatus_Translate"
	getStatus := GetStatus(serverFactory)

	return func(auth model.Authorization, t txn.PostStatus_Translate) (object.Translation, error) {

		// RULE: Translations cost the server money, so only signed-in users may ask for one
		if !auth.IsAuthenticated() {
			return object.Translation{}, derp.Unauthorized(location, "Sign in to translate posts")
		}

		// Load the status the same way GetStatus does, which also checks that this user may see it
		status, err := getStatus(auth, txn.GetStatus{Host: t.Host, ID: t.ID})

		if err != nil {
			return object.Translation{}, derp.Wrap(err, location, "Loading status", t.ID)
		}

		// Get a database session for this request
		factory, session, cancel, err := statusSession(serverFactory, t.Host, location)

		if err != nil {
			return object.Translation{}, err
		}

		defer cancel()

		// Translate it with this Domain's vendor
		result, err := translateStatus(status, t.Lang, func(texts []string, source string, target string) (translator.Result, error) {
			return factory.Translate().Translate(session, texts, source, target)
		})

		if err != nil {
			return object.Translation{}, derp.Wrap(err, location, "Translating status", t.ID)
		}

		// Bonjour, monde
		return result, nil
	}
}

// https://docs.joinmastodon.org/methods/statuses/#favourite
func PostStatus_Favourite(serverFactory *server.Factory) func(model.Authorization, txn.PostStatus_Favourite) (object.Status, error) {

	return func(auth model.Authorization, t txn.PostStatus_Favourite) (object.Status, error) {
		return reactToStatus(serverFactory, t.Host, auth, t.ID, vocab.ActivityTypeLike, "👍", false, "handler.mastodon_PostStatus_Favourite")
	}
}

// https://docs.joinmastodon.org/methods/statuses/#unfavourite
func PostStatus_Unfavourite(serverFactory *server.Factory) func(model.Authorization, txn.PostStatus_Unfavourite) (object.Status, error) {

	return func(auth model.Authorization, t txn.PostStatus_Unfavourite) (object.Status, error) {
		return reactToStatus(serverFactory, t.Host, auth, t.ID, vocab.ActivityTypeLike, "", true, "handler.mastodon_PostStatus_Unfavourite")
	}
}

// https://docs.joinmastodon.org/methods/statuses/#boost
func PostStatus_Reblog(serverFactory *server.Factory) func(model.Authorization, txn.PostStatus_Reblog) (object.Status, error) {

	return func(auth model.Authorization, t txn.PostStatus_Reblog) (object.Status, error) {
		return reactToStatus(serverFactory, t.Host, auth, t.ID, vocab.ActivityTypeAnnounce, "", false, "handler.mastodon_PostStatus_Reblog")
	}
}

// https://docs.joinmastodon.org/methods/statuses/#unreblog
func PostStatus_Unreblog(serverFactory *server.Factory) func(model.Authorization, txn.PostStatus_Unreblog) (object.Status, error) {

	return func(auth model.Authorization, t txn.PostStatus_Unreblog) (object.Status, error) {
		return reactToStatus(serverFactory, t.Host, auth, t.ID, vocab.ActivityTypeAnnounce, "", true, "handler.mastodon_PostStatus_Unreblog")
	}
}

// reactToStatus sets (or, when undo is true, clears) the caller's response of the given
// type on the post behind a status ID, and returns that post -- a NewsItem in the feed,
// an encoded remote URL, or a post made on this server.
func reactToStatus(serverFactory *server.Factory, host string, auth model.Authorization, statusID string, responseType string, content string, undo bool, location string) (object.Status, error) {

	factory, err := serverFactory.ByHostname(host)

	if err != nil {
		return object.Status{}, derp.Wrap(err, location, "Unrecognized Domain")
	}

	session, cancel, err := factory.Session(time.Minute)

	if err != nil {
		return object.Status{}, derp.Wrap(err, location, "Creating session")
	}

	defer cancel()

	user := model.NewUser()

	if err := factory.User().LoadByID(session, auth.UserID, &user); err != nil {
		return object.Status{}, derp.Wrap(err, location, "Loading user")
	}

	// Find the post: a NewsItem in the feed, the URL encoded in the ID, or a local Stream
	message := model.NewNewsItem()
	postURL := ""
	inFeed := false
	localStreamID := primitive.NilObjectID

	switch err := loadNewsItemByStatusID(factory, session, auth.UserID, statusID, &message); {

	case err == nil:
		postURL = message.URL
		inFeed = true

	case derp.IsNotFound(err):

		if encodedURL, ok := model.DecodeRemoteStatusID(statusID); ok {
			postURL = encodedURL
			break
		}

		// A post made on this server is reached by its own ID
		stream := model.NewStream()

		if streamErr := loadStreamByStatusID(factory, session, statusID, &stream); streamErr != nil {
			return object.Status{}, derp.Wrap(err, location, "Loading message")
		}

		if viewErr := userCanStream(factory, session, &auth, &stream, "view"); viewErr != nil {
			return object.Status{}, derp.Wrap(viewErr, location, "Viewing stream")
		}

		postURL = stream.ActivityPubURL()
		localStreamID = stream.StreamID

	default:
		return object.Status{}, derp.Wrap(err, location, "Loading message")
	}

	responseService := factory.Response()

	if undo {
		err = responseService.UnsetResponse(session, &user, postURL, responseType)
	} else {
		err = responseService.SetResponse(session, &user, postURL, responseType, content)
	}

	if err != nil {
		return object.Status{}, derp.Wrap(err, location, "Saving response")
	}

	if inFeed {
		return reloadedStatus(factory, session, auth, message.NewsItemID, location)
	}

	if !localStreamID.IsZero() {
		return reloadedStreamStatus(factory, session, auth, localStreamID, location)
	}

	return statusForPostURL(factory, session, auth, postURL, location)
}

// reloadedStreamStatus re-reads a post made on this server and returns it as a Status with the
// caller's own reactions, so a reaction answers with the post's updated counts.
func reloadedStreamStatus(factory *service.Factory, session data.Session, auth model.Authorization, streamID primitive.ObjectID, location string) (object.Status, error) {

	stream := model.NewStream()

	if err := factory.Stream().LoadByID(session, streamID, &stream); err != nil {
		return object.Status{}, derp.Wrap(err, location, "Reloading stream", streamID)
	}

	return reactedStatus(factory, session, auth, &stream), nil
}

// statusForPostURL builds the Status for a post that has no NewsItem, straight
// from the post document, with the caller's own favourite/boost state filled in.
func statusForPostURL(factory *service.Factory, session data.Session, auth model.Authorization, postURL string, location string) (object.Status, error) {

	client := factory.ActivityStream().UserClient(auth.UserID)

	// A direct message comes from the User's own inbox, and any other post from its own server
	status, _, found := directMessageStatusForURL(client, factory, session, auth, postURL, newAccountMemo())

	if !found {

		post, err := client.Load(postURL, ascache.WithStaleAllowed())

		if err != nil {
			return object.Status{}, derp.Wrap(err, location, "Loading post", postURL)
		}

		status = documentToStatus(post, accountForActor(client, factory, session, auth, model.DocumentAuthorURL(post), newAccountMemo()))
		applyRemoteReply(&status, client, factory, session, post)
		applyLinkCard(factory, session, &status)
	}

	// Mark what the User has already done with this post
	responseService := factory.Response()
	response := model.NewResponse()

	status.Favourited = responseService.LoadByUserAndObject(session, auth.UserID, postURL, vocab.ActivityTypeLike, &response) == nil
	status.Reblogged = responseService.LoadByUserAndObject(session, auth.UserID, postURL, vocab.ActivityTypeAnnounce, &response) == nil
	status.Bookmarked = isBookmarked(factory, session, auth.UserID, postURL)

	return status, nil
}

// https://docs.joinmastodon.org/methods/statuses/#mute
func PostStatus_Mute(serverFactory *server.Factory) func(model.Authorization, txn.PostStatus_Mute) (object.Status, error) {

	const location = "handler.mastodon_PostStatus_Mute"

	return func(auth model.Authorization, t txn.PostStatus_Mute) (object.Status, error) {

		// Get the factory for this Domain
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Status{}, derp.Wrap(err, location, "Invalid Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Status{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Load the message from the database
		newsFeedService := factory.NewsFeed()
		message := model.NewNewsItem()

		if err := loadNewsItemByStatusID(factory, session, auth.UserID, t.ID, &message); err != nil {
			return object.Status{}, derp.Wrap(err, location, "Retrieving message")
		}

		// Mark the message as Muted
		if err := newsFeedService.MarkMuted(session, &message); err != nil {
			return object.Status{}, derp.Wrap(err, location, "Muting message")
		}

		return message.Toot(factory.Host()), nil
	}
}

// https://docs.joinmastodon.org/methods/statuses/#unmute
func PostStatus_Unmute(serverFactory *server.Factory) func(model.Authorization, txn.PostStatus_Unmute) (object.Status, error) {

	const location = "handler.mastodon.PostStatus_Unmute"

	return func(auth model.Authorization, t txn.PostStatus_Unmute) (object.Status, error) {

		// Get the factory for this Domain
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Status{}, derp.Wrap(err, location, "Invalid Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Status{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Load the message from the database
		newsFeedService := factory.NewsFeed()
		message := model.NewNewsItem()

		if err := loadNewsItemByStatusID(factory, session, auth.UserID, t.ID, &message); err != nil {
			return object.Status{}, derp.Wrap(err, location, "Retrieving message")
		}

		// Mark the message as Unmuted
		if err := newsFeedService.MarkUnmuted(session, &message); err != nil {
			return object.Status{}, derp.Wrap(err, location, "Unmuting message")
		}

		return message.Toot(factory.Host()), nil
	}
}

// https://docs.joinmastodon.org/methods/statuses/#pin
func PostStatus_Pin(serverFactory *server.Factory) func(model.Authorization, txn.PostStatus_Pin) (object.Status, error) {

	return func(auth model.Authorization, t txn.PostStatus_Pin) (object.Status, error) {
		return setStatusPinned(serverFactory, auth, t.Host, t.ID, true, "handler.mastodon.PostStatus_Pin")
	}
}

// https://docs.joinmastodon.org/methods/statuses/#unpin
func PostStatus_Unpin(serverFactory *server.Factory) func(model.Authorization, txn.PostStatus_Unpin) (object.Status, error) {

	return func(auth model.Authorization, t txn.PostStatus_Unpin) (object.Status, error) {
		return setStatusPinned(serverFactory, auth, t.Host, t.ID, false, "handler.mastodon.PostStatus_Unpin")
	}
}

// setStatusPinned features (pins) or unfeatures one of the caller's own posts. A pin is
// Stream.IsFeatured -- the same flag that fills the user's ActivityPub "featured" collection
// (service.Stream.QueryFeaturedByUser), so pins made here federate the same way.
func setStatusPinned(serverFactory *server.Factory, auth model.Authorization, host string, statusID string, pinned bool, location string) (object.Status, error) {

	factory, session, cancel, err := statusSession(serverFactory, host, location)

	if err != nil {
		return object.Status{}, err
	}

	defer cancel()

	stream := model.NewStream()

	if err := loadStreamByStatusID(factory, session, statusID, &stream); err != nil {
		return object.Status{}, derp.Wrap(err, location, "Loading stream", statusID)
	}

	// RULE: pinning is a write, so it is for the author or a domain owner (see userOwnsStream)
	if err := userOwnsStream(&auth, &stream); err != nil {
		return object.Status{}, derp.Wrap(err, location, "Pinning stream")
	}

	// RULE: the featured collection is read by parentId == userId, so only a post in the
	// caller's own outbox can be pinned (a domain owner is authorized above, not here).
	if stream.ParentID != auth.UserID {
		return object.Status{}, derp.BadRequest(location, "Only your own posts can be pinned")
	}

	if stream.IsFeatured != pinned {

		stream.IsFeatured = pinned

		if err := factory.Stream().Save(session, &stream, "Pinned via Mastodon API"); err != nil {
			return object.Status{}, derp.Wrap(err, location, "Saving stream")
		}
	}

	return reactedStatus(factory, session, auth, &stream), nil
}

// loadStreamByStatusID loads the Stream behind a status ID -- the Stream's hex ID (what
// Stream.Toot hands out) or, failing that, its URL.
func loadStreamByStatusID(factory *service.Factory, session data.Session, statusID string, stream *model.Stream) error {

	statusID = unwrapBoostID(statusID)

	if streamID, err := primitive.ObjectIDFromHex(statusID); err == nil {
		return factory.Stream().LoadByID(session, streamID, stream)
	}

	return factory.Stream().LoadByURL(session, statusID, stream)
}

// https://docs.joinmastodon.org/methods/statuses/#edit
func PutStatus(serverFactory *server.Factory) func(model.Authorization, txn.PutStatus) (object.Status, error) {

	const location = "handler.mastodon.PutStatus"

	return func(auth model.Authorization, t txn.PutStatus) (object.Status, error) {

		// RULE: Emissary has no polls, so an edit that adds one is refused rather than saved without it
		if len(t.Poll.Options) > 0 {
			return object.Status{}, errPollsNotSupported(location)
		}

		// RULE: An edit is held to the same length as a new post
		if err := checkStatusLength(t.Status, t.SpoilerText, location); err != nil {
			return object.Status{}, err
		}

		// RULE: t.ID is whatever this API handed the client back for the status (a Stream's
		// hex ID, ordinarily) -- never necessarily its own URL, which LoadByURL alone required
		// and made every edit 404 (see loadStreamByStatusID / DeleteStatus's identical fix).
		factory, session, cancel, err := statusSession(serverFactory, t.Host, location)

		if err != nil {
			return object.Status{}, err
		}

		defer cancel()

		stream := model.NewStream()

		if err := loadStreamByStatusID(factory, session, t.ID, &stream); err != nil {
			return object.Status{}, derp.Wrap(err, location, "Loading stream", t.ID)
		}

		// Validate that this user is allowed to edit this Stream.  Editing is for
		// the author or a domain owner (see userOwnsStream).
		if err := userOwnsStream(&auth, &stream); err != nil {
			return object.Status{}, derp.Wrap(err, location, "Editing stream")
		}

		// RULE: A Stream with no author is a site page, not a status.  Refused before any change, so it is
		// never rewritten as plain text or republished as the caller's own post
		if err := requireStatusAuthor(&stream, location); err != nil {
			return object.Status{}, err
		}

		// RULE: Rebuild via contentService.New, not just .Raw -- .HTML is what every reader
		// (tootStream, the web page, federation) actually renders.

		// RULE: Clients edit in plain text, so the edited post is stored as TEXT whatever its format
		// was. Writing their text into an EditorJS or Markdown body would corrupt it.
		contentService := factory.Content()
		stream.Content = contentService.New(model.ContentFormatText, t.Status)
		applyContentWarning(&stream, t.SpoilerText, t.Sensitive)
		// t.Language

		// Make the status's media exactly the list the client sent, in that order.  A request with
		// no media_ids at all leaves the media alone, so a text-only edit can never drop a photo;
		// a JSON body with an empty list removes it all.
		if t.MediaIDs != nil {
			if err := setStatusMedia(factory, session, auth, &stream, t.MediaIDs); err != nil {
				return object.Status{}, derp.Wrap(err, location, "Updating media", t.ID)
			}
		}

		// Save the edit, and send a published post's new version to followers as an Update.
		// The edit is dated just before its save, which is how the streaming API knows the two.
		stream.EditDate = time.Now().Unix()

		if err := saveStatusEdit(factory, session, &stream); err != nil {
			return object.Status{}, derp.Wrap(err, location, "Saving edit", t.ID)
		}

		indexStatus(factory, session, &stream)

		return reactedStatus(factory, session, auth, &stream), nil
	}
}

// saveStatusEdit saves an edited Stream, republishing it when it is already published so its
// followers receive an Update, as an edit on the website does
func saveStatusEdit(factory *service.Factory, session data.Session, stream *model.Stream) error {

	const location = "handler.mastodon.saveStatusEdit"

	streamService := factory.Stream()

	// An unpublished Stream is only saved, so an edit never publishes a draft
	if !stream.IsPublished() {
		return streamService.Save(session, stream, "Edited via Mastodon API")
	}

	// RULE: Publish credits the post to the User it is given, so it gets the author, never
	// the caller, who may be a domain owner moderating someone else's post
	if err := requireStatusAuthor(stream, location); err != nil {
		return err
	}

	authorID := stream.AttributedTo.UserID

	author := model.NewUser()

	if err := factory.User().LoadByID(session, authorID, &author); err != nil {
		return derp.Wrap(err, location, "Loading author", authorID)
	}

	// Publish saves the Stream, so there is no separate save.  Keeping the current state keeps
	// the Stream in the outbox, and the outbox task sends followers an Update when the post changed.
	if err := streamService.Publish(session, &author, stream, stream.StateID.Value(), false); err != nil {
		return derp.Wrap(err, location, "Republishing stream", stream.StreamID)
	}

	// Signed, sealed, re-delivered.
	return nil
}

// GetStatus_History returns a status's current version as its only revision
// https://docs.joinmastodon.org/methods/statuses/#history
func GetStatus_History(serverFactory *server.Factory) func(model.Authorization, txn.GetStatus_History) ([]object.StatusEdit, error) {

	// Emissary keeps no earlier versions of a post

	const location = "handler.mastodon.GetStatus_History"

	// GetStatus resolves every kind of status ID and applies the same view permissions
	getStatus := GetStatus(serverFactory)

	return func(auth model.Authorization, t txn.GetStatus_History) ([]object.StatusEdit, error) {

		status, err := getStatus(auth, txn.GetStatus(t))

		if err != nil {
			return nil, derp.Wrap(err, location, "Loading status", t.ID)
		}

		return []object.StatusEdit{statusEdit(status)}, nil
	}
}

// statusEdit describes a status as one revision, dated by its last edit when it has one.
func statusEdit(status object.Status) object.StatusEdit {

	createdAt := status.EditedAt

	if createdAt == "" {
		createdAt = status.CreatedAt
	}

	// Clients decode these as arrays, so an absent list is sent as an empty one
	media := []object.MediaAttachment(status.MediaAttachments)

	if media == nil {
		media = []object.MediaAttachment{}
	}

	emojis := []object.CustomEmoji(status.Emojis)

	if emojis == nil {
		emojis = []object.CustomEmoji{}
	}

	return object.StatusEdit{
		Content:          status.Content,
		SpoilerText:      status.SpoilerText,
		Sensitive:        status.Sensitive,
		CreatedAt:        createdAt,
		Account:          status.Account,
		Poll:             status.Poll,
		MediaAttachments: media,
		Emojis:           emojis,
	}
}

// https://docs.joinmastodon.org/methods/statuses/#source
func GetStatus_Source(serverFactory *server.Factory) func(model.Authorization, txn.GetStatus_Source) (object.StatusSource, error) {

	const location = "handler.mastodon.GetStatus_Source"

	return func(auth model.Authorization, t txn.GetStatus_Source) (object.StatusSource, error) {

		// RULE: see PutStatus -- t.ID needs the same ID-shape resolution, not LoadByURL alone.
		factory, session, cancel, err := statusSession(serverFactory, t.Host, location)

		if err != nil {
			return object.StatusSource{}, err
		}

		defer cancel()

		stream := model.NewStream()

		if err := loadStreamByStatusID(factory, session, t.ID, &stream); err != nil {
			return object.StatusSource{}, derp.Wrap(err, location, "Loading stream", t.ID)
		}

		// Validate that this user is allowed to view this Stream
		if err := userCanStream(factory, session, &auth, &stream, "view"); err != nil {
			return object.StatusSource{}, derp.Wrap(err, location, "Viewing stream")
		}

		// The source names the status by the same ID the client edits it with
		result := object.StatusSource{
			ID:          stream.StreamID.Hex(),
			Text:        stream.Content.Raw,
			SpoilerText: stream.ContentWarning(),
		}

		return result, nil
	}
}

// requireStatusAuthor returns a 422 for a Stream that names no author, which the Mastodon API cannot edit
func requireStatusAuthor(stream *model.Stream, location string) error {

	if stream.AttributedTo.UserID.IsZero() {
		return derp.BadRequest(location, "This post has no author, so it cannot be edited here", stream.StreamID, derp.WithCode(http.StatusUnprocessableEntity))
	}

	return nil
}

// statusURLPattern finds the web addresses in a post, which count as a fixed length
var statusURLPattern = regexp.MustCompile(`https?://[^\s<>"]+`)

// statusMentionPattern finds "@user@domain" mentions, whose domain does not count toward the length
var statusMentionPattern = regexp.MustCompile(`(@[\p{L}\p{N}_.-]+)@[\p{L}\p{N}.-]+\.[\p{L}]+`)

// statusLength counts a post's text and content warning the way Mastodon does: every web address
// counts as instanceCharactersPerURL, and a mention counts only its "@user" part
func statusLength(text string, spoilerText string) int {

	text = statusURLPattern.ReplaceAllString(text, strings.Repeat("x", instanceCharactersPerURL))
	text = statusMentionPattern.ReplaceAllString(text, "$1")

	// Count what the reader sees as one character (an emoji, a flag, an accented letter) as one
	return uniseg.GraphemeClusterCount(text) + uniseg.GraphemeClusterCount(spoilerText)
}

// checkStatusLength refuses a post longer than the limit this server advertises
func checkStatusLength(text string, spoilerText string, location string) error {

	if length := statusLength(text, spoilerText); length > instanceMaxCharacters {
		return derp.BadRequest(location, "Text is too long", length, instanceMaxCharacters, derp.WithCode(http.StatusUnprocessableEntity))
	}

	return nil
}

// errPollsNotSupported is the 422 that a post or edit with a poll gets
func errPollsNotSupported(location string) error {

	// The app shows this message, instead of the post going out without its poll
	return derp.BadRequest(location, "Polls are not supported on this server yet", derp.WithCode(http.StatusUnprocessableEntity))
}
