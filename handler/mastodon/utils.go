package mastodon

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// tootGetter is any ranked model object that can render itself as a Mastodon API object
type tootGetter[Result any] interface {
	Toot() Result
	rankGetter
}

// rankGetter is any object that exposes the rank used to paginate Mastodon API results
type rankGetter interface {
	GetRank() int64
}

// getSliceOfToots maps a slice of "tootGetters" into a slice of toot objects
// The specific type of the result objects is determined by the `Toot()` method.
func getSliceOfToots[In tootGetter[Out], Out any](slice []In) []Out {

	results := make([]Out, len(slice))

	for i, value := range slice {
		results[i] = value.Toot()
	}

	return results
}

// pageLimit clamps a client-supplied "limit" to Mastodon's documented default
// (20) and max (40) for list endpoints. A zero/omitted limit means "no limit"
// to option.MaxRows, which defeats pagination entirely -- every page would
// return the whole feed regardless of what the client asked for.
func pageLimit(limit int64) int64 {

	if limit <= 0 {
		return 20
	}

	if limit > 40 {
		return 40
	}

	return limit
}

// getPageInfo uses the GetRank() interface method to calclate
// the MaxID and MinID values for a slice of tootGetters
func getPageInfo[In rankGetter](slice []In) toot.PageInfo {

	result := toot.PageInfo{}

	if length := len(slice); length > 0 {
		last := length - 1
		result.MaxID = strconv.FormatInt(slice[last].GetRank(), 10)
		result.MinID = strconv.FormatInt(slice[0].GetRank(), 10)
	}

	return result
}

// datePageInfo builds paging cursors from the create dates of a newest-first page of records. The
// next page is offered only when the page came back full, since a short page is the end of the list.
func datePageInfo(dates []int64, limit int64) toot.PageInfo {

	result := toot.PageInfo{}

	if length := len(dates); length > 0 {
		result.MinID = strconv.FormatInt(dates[0], 10)

		if int64(length) >= limit {
			result.MaxID = strconv.FormatInt(dates[length-1], 10)
		}
	}

	return result
}

// queryExpression converts data from a txn.QueryPager into an exp.Expression
// that can be used to filter database queries.
//
// RULE: min_id/since_id mean "newer than" (greater); max_id means "older
// than" (less). MinID using AndLessThan was backwards.
func queryExpression(queryPager txn.QueryPager) exp.Expression {
	return queryExpressionByField(queryPager, "createDate")
}

// queryExpressionByField is queryExpression's counterpart for model types whose
// GetRank() does NOT return CreateDate. Folder/Stream/NewsItem's GetRank()
// returns their own "rank" field instead (see rankGetter's implementations
// across model/), independent of when the row was created -- federated
// content can arrive with a publish date days before it's ingested.
//
// getPageInfo builds MaxID/MinID from whatever GetRank() returns, so filtering
// pagination against a different field than the cursor was minted from
// compares two unrelated numbers and can hand back items the caller already
// has.
func queryExpressionByField(queryPager txn.QueryPager, fieldName string) exp.Expression {
	return queryExpressionWithCursors(queryPager, fieldName, nil)
}

// cursorResolver returns the paging field's value for the record with this ID, or false when there is none
type cursorResolver func(id primitive.ObjectID) (int64, bool)

// queryExpressionWithCursors is queryExpressionByField for lists whose clients page by record ID,
// resolving an ObjectID cursor to that record's own field value with resolve
func queryExpressionWithCursors(queryPager txn.QueryPager, fieldName string, resolve cursorResolver) exp.Expression {

	// Clients such as Ice Cubes send the newest item's own ID as min_id

	var result exp.Expression = exp.All()

	params := queryPager.QueryPage()

	if minID, ok := cursorValue(params.MinID, resolve); ok {
		result = result.AndGreaterThan(fieldName, minID)
	}

	if maxID, ok := cursorValue(params.MaxID, resolve); ok {
		result = result.AndLessThan(fieldName, maxID)
	}

	if sinceID, ok := cursorValue(params.SinceID, resolve); ok {
		result = result.AndGreaterThan(fieldName, sinceID)
	}

	return result
}

// hasPageCursor reports whether a request asks for a page relative to one it already has
func hasPageCursor(queryPager txn.QueryPager) bool {
	params := queryPager.QueryPage()
	return params.MaxID != "" || params.MinID != "" || params.SinceID != ""
}

// cursorValue converts one paging cursor into the paging field's value. A number is used as-is; an
// ObjectID is resolved when a resolver is given. An empty or unusable cursor reports false.
func cursorValue(cursor string, resolve cursorResolver) (int64, bool) {

	if cursor == "" {
		return 0, false
	}

	if value, err := strconv.ParseInt(cursor, 10, 64); err == nil {
		return value, true
	}

	if resolve == nil {
		return 0, false
	}

	// A boost's "b" ID pages from the NewsItem inside it
	id, err := primitive.ObjectIDFromHex(unwrapBoostID(cursor))

	if err != nil {
		return 0, false
	}

	return resolve(id)
}

// boostWrapperID returns the status ID of the boost wrapper around a timeline post
func boostWrapperID(statusID string) string {
	return "b" + statusID
}

// unwrapBoostID returns the post ID inside a boost wrapper's ID, or the ID unchanged when it is not one
func unwrapBoostID(statusID string) string {

	// RULE: Only "b" plus a whole ObjectID counts, so a URL or an encoded ID is never altered
	if inner, ok := strings.CutPrefix(statusID, "b"); ok {
		if _, err := primitive.ObjectIDFromHex(inner); err == nil {
			return inner
		}
	}

	return statusID
}

// loadNewsItemByStatusID loads the NewsItem behind a Mastodon status ID. Timeline
// statuses are identified by their NewsItemID (see NewsItem.Toot), but a client
// may also send the post's URL, or the encoded URL of a post that isn't in the
// feed (see model.EncodeRemoteStatusID).
func loadNewsItemByStatusID(factory *service.Factory, session data.Session, userID primitive.ObjectID, statusID string, newsItem *model.NewsItem) error {
	return loadNewsItemFrom(factory.NewsFeed(), session, userID, statusID, newsItem)
}

// newsItemLoader loads one of a User's NewsItems by its ID or by its post's URL
type newsItemLoader interface {
	LoadByID(session data.Session, userID primitive.ObjectID, newsItemID primitive.ObjectID, newsItem *model.NewsItem) error
	LoadByURL(session data.Session, userID primitive.ObjectID, url string, newsItem *model.NewsItem) error
}

// loadNewsItemFrom loads the NewsItem behind a Mastodon status ID from the provided loader
func loadNewsItemFrom(loader newsItemLoader, session data.Session, userID primitive.ObjectID, statusID string, newsItem *model.NewsItem) error {

	statusID = unwrapBoostID(statusID)

	if newsItemID, err := primitive.ObjectIDFromHex(statusID); err == nil {
		return loader.LoadByID(session, userID, newsItemID, newsItem)
	}

	if postURL, ok := model.DecodeRemoteStatusID(statusID); ok {
		return loader.LoadByURL(session, userID, postURL, newsItem)
	}

	return loader.LoadByURL(session, userID, statusID, newsItem)
}

// reloadedStatus re-reads a NewsItem and returns it as a full Status, so a write
// endpoint (favourite, etc.) answers with the same object a timeline would.
func reloadedStatus(factory *service.Factory, session data.Session, auth model.Authorization, newsItemID primitive.ObjectID, location string) (object.Status, error) {

	newsItem := model.NewNewsItem()

	if err := factory.NewsFeed().LoadByID(session, auth.UserID, newsItemID, &newsItem); err != nil {
		return object.Status{}, derp.Wrap(err, location, "Reloading message")
	}

	return newsItemsToPosts(factory, session, auth, []model.NewsItem{newsItem})[0], nil
}

// getStreamFromURL is a convenience function that combines the following
// steps: 1) locate the domain from the provided Stream URL, 2) load the
// requested stream from the database, and 3) return the Stream and corresponding
// StreamService to the caller.
func getStreamFromURL(serverFactory *server.Factory, streamURL string) (*service.Factory, *service.Stream, model.Stream, error) {

	const location = "handler.getStreamFromURL"

	// Parse the URL to 1) validate it's legit, and 2) extract the domain name
	parsedURL, err := url.Parse(streamURL)

	if err != nil {
		return nil, nil, model.Stream{}, derp.Wrap(err, location, "Invalid URI")
	}

	// Get the factory for this Domain
	factory, err := serverFactory.ByHostname(parsedURL.Host)

	if err != nil {
		return nil, nil, model.Stream{}, derp.Wrap(err, location, "Unrecognized Domain")
	}

	// Get a database session for this request
	session, cancel, err := factory.Session(time.Minute)

	if err != nil {
		return nil, nil, model.Stream{}, derp.Wrap(err, location, "Creating session")
	}

	defer cancel()

	// Try to load the requested Stream using its URL
	streamService := factory.Stream()
	stream := model.NewStream()

	if err := streamService.LoadByURL(session, streamURL, &stream); err != nil {
		return nil, nil, model.Stream{}, derp.Wrap(err, location, "Loading stream")
	}

	// Return values to the caller.
	return factory, streamService, stream, nil

}

// userCanStream loads the Template for the provided Stream and verifies that the
// authorization is allowed to perform the named READ action (e.g. "view") on it.
// It returns nil when the action is permitted, and a Forbidden error (or a wrapped
// internal error) otherwise. Reads follow the Stream's template/state visibility
// policy, so a published post is world-readable while a restricted one is not.
//
// Write operations (edit, delete) do NOT use this gate: the Mastodon API's contract
// is that a status belongs to one account, so writes are author-only via
// userOwnsStream, independent of whatever roles the template happens to grant.
func userCanStream(factory *service.Factory, session data.Session, authorization *model.Authorization, stream *model.Stream, actionID string) error {

	const location = "handler.mastodon.userCanStream"

	// Load the Template for this Stream
	template, err := factory.Template().Load(stream.TemplateID)

	if err != nil {
		return derp.Wrap(err, location, "Loading template")
	}

	// Check permissions for the requested action
	allowed, err := factory.Permission().UserCan(session, authorization, &template, stream, actionID)

	if err != nil {
		return derp.Wrap(err, location, "Checking permissions")
	}

	if !allowed {
		return derp.Forbidden(location, "User is not authorized to perform this action", "ActionID: "+actionID)
	}

	return nil
}

// userOwnsStream verifies that the authorization is allowed to modify (edit or
// delete) the provided Stream via the Mastodon API. This mirrors Mastodon's model,
// where a status belongs to a single account: only the author may modify it. Domain
// owners are also permitted, so server moderation can take a post down. Unlike
// userCanStream, this deliberately ignores the template's access list — a Mastodon
// write must never be granted to a non-author just because a template shares an
// "edit" or "delete" role with a group.
func userOwnsStream(authorization *model.Authorization, stream *model.Stream) error {

	const location = "handler.mastodon.userOwnsStream"

	if stream.IsAuthor(authorization.UserID) {
		return nil
	}

	if authorization.DomainOwner {
		return nil
	}

	return derp.Forbidden(location, "User is not authorized to modify this stream")
}

// tagsForStream converts a Stream's #hashtags into Mastodon tags, with the Mastodon-shaped
// URL clients need (see apiHashtagURL).
func tagsForStream(stream *model.Stream) []object.StatusTag {

	hashtags := model.TagsOfType(stream.Tags, vocab.LinkTypeHashtag)
	tags := make([]object.StatusTag, 0, len(hashtags))

	parsed, err := url.Parse(stream.URL)

	if err != nil || parsed.Host == "" {
		return tags
	}

	origin := parsed.Scheme + "://" + parsed.Host

	for _, tag := range hashtags {
		tags = append(tags, object.StatusTag{Name: tag.Name, URL: apiHashtagURL(origin, tag.Name)})
	}

	return tags
}

// tootStream converts a Stream into a Mastodon status, adding its hashtags and the hashtag
// link markup (see tagsForStream and markHashtagLinks).
func tootStream(factory *service.Factory, session data.Session, stream *model.Stream) object.Status {

	status := stream.Toot(factory.Host())
	status.InReplyToID, status.InReplyToAccountID = replyIDs(factory, session, stream)
	status.Tags = tagsForStream(stream)
	status.Mentions = mentionsForStream(stream, func(acct string) string {
		return knownProfileURL(factory, session, stream.ParentID, acct)
	})
	status.Content = markMentionLinks(markHashtagLinks(status.Content, status.Tags), status.Mentions)
	status.MediaAttachments = streamMediaAttachments(factory, session, stream)

	if isArticle(stream) {
		applyArticle(&status, stream)
	}

	return status
}

// streamMediaAttachments returns a Stream's own uploaded media (see PostMedia/setStatusMedia),
// in the Mastodon shape. A Stream with none, or a lookup failure, yields an empty (never nil)
// slice -- the API always returns a real array for this field.
func streamMediaAttachments(factory *service.Factory, session data.Session, stream *model.Stream) []object.MediaAttachment {

	attachments, err := factory.Attachment().QueryByObjectID(session, model.AttachmentObjectTypeStream, stream.StreamID)

	if err != nil {
		derp.Report(derp.Wrap(err, "handler.mastodon.streamMediaAttachments", "Querying attachments", stream.StreamID))
		return []object.MediaAttachment{}
	}

	result := make([]object.MediaAttachment, len(attachments))

	for index := range attachments {
		result[index] = attachmentToMediaAttachment(attachments[index])
	}

	return result
}

// tootUser converts a User into a Mastodon account, adding the post count and last post date
// that need a query (User.Toot has no database access). The counts are the posts the caller
// may see. A failed lookup is reported and leaves them zero, since it should not fail the account.
func tootUser(factory *service.Factory, session data.Session, auth model.Authorization, user *model.User) object.Account {

	account := user.Toot(factory.Host())

	count, newest, err := factory.Stream().SummarizeByUser(session, auth, user.UserID)

	if err != nil {
		derp.Report(derp.Wrap(err, "handler.mastodon.tootUser", "Counting posts", user.UserID))
		return account
	}

	account.StatusesCount = int(count)

	if newest > 0 {
		account.LastStatusAt = time.Unix(newest, 0).UTC().Format("2006-01-02")
	}

	return account
}

// markReacted sets Favourited and Reblogged on every status (matched by its URI) that the User
// has liked or boosted, with a single query for the whole list.
func markReacted(factory *service.Factory, session data.Session, userID primitive.ObjectID, statuses []object.Status) {

	// RULE: An anonymous caller has no reactions, and a zero userId would match remote reactors' responses
	if userID.IsZero() {
		return
	}

	urls := make([]string, 0, len(statuses))

	for _, status := range statuses {
		if status.URI != "" {
			urls = append(urls, status.URI)
		}
	}

	responses, err := factory.Response().QueryByUserAndObjects(session, userID, urls)

	if err != nil {
		derp.Report(derp.Wrap(err, "handler.mastodon.markReacted", "Looking up reactions"))
		return
	}

	liked := make(map[string]bool, len(responses))
	boosted := make(map[string]bool, len(responses))

	for _, response := range responses {
		switch response.Type {
		case vocab.ActivityTypeLike:
			liked[response.Object] = true
		case vocab.ActivityTypeAnnounce:
			boosted[response.Object] = true
		}
	}

	for index := range statuses {
		statuses[index].Favourited = liked[statuses[index].URI]
		statuses[index].Reblogged = boosted[statuses[index].URI]
	}
}

// reactedStatus converts a Stream into a Status carrying the caller's own reaction and bookmark state.
func reactedStatus(factory *service.Factory, session data.Session, auth model.Authorization, stream *model.Stream) object.Status {

	statuses := []object.Status{tootStream(factory, session, stream)}
	markReacted(factory, session, auth.UserID, statuses)
	markBookmarked(factory, session, auth.UserID, statuses)

	return statuses[0]
}

// tootCredentialUser converts the signed-in User into the account a client edits its profile from,
// which adds the plain-text source values the app sends back whenever it saves the profile.
func tootCredentialUser(factory *service.Factory, session data.Session, auth model.Authorization, user *model.User) object.Account {

	account := tootUser(factory, session, auth, user)

	account.Source = &object.AccountSource{
		Note:    user.StatusMessage,
		Fields:  user.TootSourceFields(),
		Privacy: "public",
	}

	return account
}

// replyIDs returns the status ID and author's account ID of the post a Stream replies to,
// or empty values when the Stream is not a reply.
func replyIDs(factory *service.Factory, session data.Session, stream *model.Stream) (string, string) {

	if stream.InReplyTo == "" {
		return "", ""
	}

	parent := model.NewStream()

	if err := factory.Stream().LoadByURL(session, stream.InReplyTo, &parent); err != nil {
		return replyIDsFor(stream.InReplyTo, nil)
	}

	return replyIDsFor(stream.InReplyTo, &parent)
}

// replyIDsFor builds the reply IDs from a parent post's URL and, when the parent is a Stream on
// this server, the Stream itself. The author of any other parent is not known without fetching it.
func replyIDsFor(parentURL string, parent *model.Stream) (string, string) {

	if parent == nil {
		return model.EncodeRemoteStatusID(parentURL), ""
	}

	// Only the account ID is read here, which never depends on the host
	return parent.StreamID.Hex(), parent.AttributedTo.Toot("").ID
}
