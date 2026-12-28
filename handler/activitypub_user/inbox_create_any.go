package activitypub_user

import (
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// init registers the Create and Update handlers, and the object types that are deliberately ignored
func init() {

	// Wildcard to handle Create/Update of (nearlly) any type
	inboxRouter.Add(vocab.ActivityTypeCreate, vocab.Any, inbox_CreateOrUpdate)
	inboxRouter.Add(vocab.ActivityTypeUpdate, vocab.Any, inbox_CreateOrUpdate)

	// These values are skipped
	inboxRouter.Add(vocab.ActivityTypeCreate, vocab.ObjectTypeRelationship, inbox_Unknown)
	inboxRouter.Add(vocab.ActivityTypeCreate, vocab.ObjectTypeProfile, inbox_Unknown)
	inboxRouter.Add(vocab.ActivityTypeCreate, vocab.ObjectTypeTombstone, inbox_Unknown)

	inboxRouter.Add(vocab.ActivityTypeUpdate, vocab.ObjectTypeRelationship, inbox_Unknown)
	inboxRouter.Add(vocab.ActivityTypeUpdate, vocab.ObjectTypeProfile, inbox_Unknown)
	inboxRouter.Add(vocab.ActivityTypeUpdate, vocab.ObjectTypeTombstone, inbox_Unknown)
}

// inbox_CreateOrUpdate adds a Create or Update activity to the User's newsfeed and threads, unless it is a direct message
func inbox_CreateOrUpdate(context Context, activity streams.Document) error {

	const location = "handler.activitypub_user.inbox_CreateOrUpdate"

	// RULE: A direct message is already in the User's inbox, where the chat client reads it. Every
	// other post goes on to the newsfeed, a followers-only or limited one included.
	if activity.NotPublic() && context.factory.Inbox().IsDirect(context.session, context.user.UserID, activity) {
		return nil
	}

	// Locate the object of this Create or Update.  If the object is embedded inline, use it
	// directly.  If it is a bare URL, load it from the Interwebs -- and treat a load failure as
	// a (retryable) error, so a transient network problem does not silently drop the news item.
	document := activity.Object()

	if document.IsString() {

		loaded, err := document.Load()

		if err != nil {
			return derp.Wrap(err, location, "Loading embedded object", "objectId: "+document.ID())
		}

		document = loaded
	}

	// RULE: A Create or Update must carry an object.  One that is empty, or holds another
	// activity, is dropped without an error so that the sender does not retry it.
	if document.IsNil() || document.IsActivity() {
		return nil
	}

	// Specific rules for public/private messages
	switch activity.IsPublic() {

	// Public Messages: An Update makes the cached copy of its object stale, so reload it from its origin
	case true:

		if inbox_IsOwnUpdate(activity, document) {

			// The signature collapses the copies of one Update that arrive for each local follower
			postcommit.Publish(
				context.session,
				context.factory.Queue(),
				"ReindexActivityStream",
				mapof.Any{
					"hostname": context.factory.Hostname(),
					"url":      document.ID(),
				},
				queue.WithSignature(document.ID()),
			)
		}

	// Private Messages: cache in owner's private cache.
	case false:

		// RULE: A post that is not public is kept in this User's own copy of the cache, so their newsfeed
		// reads it without a fetch. Only an inline object from its actor's own origin is trusted. (D19)
		if activity.Object().IsMap() && uri.IsSameOrigin(activity.ActorID(), document.ID()) {
			if err := context.factory.ActivityStream().SaveForUser(context.user.UserID, document); err != nil {
				derp.Report(derp.Wrap(err, location, "Saving private post for its recipient", document.ID()))
			}
		}
	}

	// Place the post into the User's newsfeed IF it came from a source they Follow. A post from a
	// non-followed actor is legitimate — most replies to this User's posts arrive from actors the
	// User does not follow — so a missing Following record is NOT an error: we skip the newsfeed
	// placement and fall through to the context/reply bookkeeping below. Returning an error here
	// would fail the whole inbox POST (which runs in a transaction — see handler.WithFactory),
	// rolling back the Reply/Mention notification created centrally in PostInbox and triggering
	// endless sender retries. (Mirrors the accept-or-silently-drop pattern in inbox_LikeOrAnnounce.)
	followingService := context.factory.Following()
	following := model.NewFollowing()

	if err := followingService.LoadByURL(context.session, context.user.UserID, activity.ActorID(), &following); err == nil {

		// Followed source: save the post into the User's newsfeed (with de-duplication).
		if err := followingService.SaveNewsItem(context.session, &following, document, model.OriginTypePrimary); err != nil {
			return derp.Wrap(err, location, "Saving news item", "userId: "+context.user.UserID.Hex(), "activityId: "+activity.ID())
		}

	} else if !derp.IsNotFound(err) {
		// A real load error, not merely "no record" -- surface it.  A genuine "not found"
		// just means this is not a followed source: no newsfeed placement, and we continue
		// to the context bookkeeping below.
		return derp.Wrap(err, location, "Loading `Following` record", context.user.UserID)
	}

	// Offer the post to anyone here who follows one of its #hashtags
	context.factory.TagFollow().QueueDelivery(context.session, document, primitive.NilObjectID)

	// RULE: A reply to our own Stream with closed replies joins neither its Replies nor its thread
	refused, err := context.factory.Stream().RefusesReply(context.session, document.InReplyTo().ID())

	if err != nil {
		return derp.Wrap(err, location, "Checking the reply policy of the parent Stream", document.ID())
	}

	if refused {
		return nil
	}

	// Add this document to a context (if necessary)
	if hasLocalReplyOrContext(document, context.factory.Host()) {

		postcommit.Publish(
			context.session,
			context.factory.Queue(),
			"AddToCollection",
			mapof.Any{
				"hostname": context.factory.Hostname(), // The host that received the activity
				"userId":   context.user.UserID.Hex(),  // The user who received the activity
				"actorId":  activity.ActorID(),         // The actor adding the item to the context
				"url":      document.ID(),              // The URL to add to a context collection
			},
		)
	}

	// Success!
	return nil
}

// inbox_IsOwnUpdate returns TRUE if the activity is an Update of an object on its actor's own origin
func inbox_IsOwnUpdate(activity streams.Document, object streams.Document) bool {

	if activity.Type() != vocab.ActivityTypeUpdate {
		return false
	}

	// RULE: An actor can refresh only the objects on its own origin (D19)
	return uri.IsSameOrigin(activity.ActorID(), object.ID())
}

// hasLocalReplyOrContext returns TRUE if the document belongs to a context that
// is owned by this server, or replies to a document that is owned by this server.
func hasLocalReplyOrContext(document streams.Document, host string) bool {

	if documentContext := document.Context(); strings.HasPrefix(documentContext, host) {
		return true
	}

	if inReplyTo := document.InReplyTo().ID(); strings.HasPrefix(inReplyTo, host) {
		return true
	}

	return false
}
