package activitypub_user

import (
	"net/http"
	"time"

	"github.com/EmissarySocial/emissary/handler/activitypub"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/hannibal/collection"
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/steranko"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// GetInboxCollection serves the User's ActivityPub inbox as a paged collection.
func GetInboxCollection(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

	// Items carry the "emissary:labels" property (4C), as the DM collections do, because this
	// collection also holds MLS from blocked senders and rows stored before a rule existed.
	inboxService := factory.Inbox()

	return collection.Serve(ctx.Response(), ctx.Request(),
		user.ActivityPubURL()+"/pub/inbox",
		inboxService.CollectionCount(session, user.UserID, exp.All()),
		inboxService.CollectionIteratorWithLabels(session, user.UserID, exp.All(), factory.Rule()),
		collection.WithSSEEndpoint(user.ActivityPubSSEEndpoint_Inbox()),
	)
}

// GetInboxCollection_DirectMessages serves the direct messages in the User's inbox. A followers-only
// post is not public either, and is not served here.
func GetInboxCollection_DirectMessages(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

	// Items carry the "emissary:labels" property (4C): persisted receive-time stamps merged with the
	// viewer's current rules, so the client can hide or annotate without its own rule engine.
	inboxService := factory.Inbox()
	criteria := exp.Equal("isDirect", true)

	return collection.Serve(ctx.Response(), ctx.Request(),
		user.ActivityPubURL()+"/pub/inbox/direct-messages",
		inboxService.CollectionCount(session, user.UserID, criteria),
		inboxService.CollectionIteratorWithLabels(session, user.UserID, criteria, factory.Rule()),
		collection.WithSSEEndpoint(user.ActivityPubSSEEndpoint_Inbox_DirectMessages()),
	)
}

// GetInboxCollection_DirectMessages_MLS serves the MLS-encrypted direct messages in the User's inbox.
func GetInboxCollection_DirectMessages_MLS(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

	const location = "handler.activitypub_user.GetInboxCollection_DirectMessages_MLS"

	// RULE: Verify that the Domain allows MLS messages for this User
	if readOnlyDomain := factory.Domain().Cached(); !readOnlyDomain.UserCanMLS(user) {
		return derp.Forbidden(location, "MLS messages not allowed for this User")
	}

	// Items carry the "emissary:labels" property (4C) -- essential here, because MLS from
	// blocked/muted senders is stored rather than dropped and the labels are how the client knows.
	inboxService := factory.Inbox()
	criteria := exp.Equal("isPublic", false).AndEqual("mediaType", vocab.MediaTypeMLS)

	return collection.Serve(ctx.Response(), ctx.Request(),
		user.ActivityPubURL()+"/pub/inbox/direct-messages/mls",
		inboxService.CollectionCount(session, user.UserID, criteria),
		inboxService.CollectionIteratorWithLabels(session, user.UserID, criteria, factory.Rule()),
		collection.WithSSEEndpoint(user.ActivityPubSSEEndpoint_Inbox_DirectMessages_MLS()),
	)
}

// PostInbox receives an inbound ActivityPub activity: it verifies the HTTP signature, drops
// duplicates, applies the Stage-2 rule gate, then saves, notifies, and routes the activity.
func PostInbox(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

	const location = "handler.activitypub_user.PostInbox"

	// Create a new Context
	context := Context{
		context: ctx,
		factory: factory,
		session: session,
		user:    user,
	}

	// Keep the start of the body, so a refused account deletion can be recognized below
	inspected := peekRequestBody(ctx.Request(), accountDeletePeekLimit)

	// Get ActivityStream service for this User
	activityService := factory.ActivityStream()
	client := activityService.UserClient(user.UserID)

	// Receive and parse the activity through the canonical inbox receive funnel: Stage-1 validators,
	// signature verification, then the reserved-namespace sanitizer. The verifier is a required
	// parameter of the funnel (BUG-19), so every inbox verifies signatures against keys loaded
	// through Emissary's client stack -- cache-aware, rules-gated, and bound by the private-IP policy.
	activity, err := activitypub.ReceiveRequest(
		ctx.Request(),
		client,
		activityService,
		factory.Rule(),
		session,
		user.UserID,
	)

	if err != nil {

		// RULE: A deleted account's key is already gone, so its farewell Delete can never verify. Accept it
		// without acting on it, as Mastodon does, so the sending server stops retrying.
		if derp.ErrorCode(err) == http.StatusUnauthorized && isAccountSelfDelete(inspected) {
			return ctx.NoContent(http.StatusAccepted)
		}

		return derp.Wrap(err, location, "Receiving ActivityPub request")
	}

	// A request that passed validation proves that its host is running again
	factory.ReviveHost(activity.ActorID())

	// Drop duplicate activities so retries and multiple deliveries are processed only once
	if inbox_IsDuplicateActivity(context, activity) {
		return nil
	}

	// Validate the Activity meets basic criteria to be processed. This is the authoritative Stage-2
	// rule gate: it computes the sender's disposition ONCE and returns it for the steps below.
	disposition, err := inbox_ValidateActivity(context, activity)

	if err != nil {
		return derp.Wrap(err, location, "Validating ActivityPub request", "activityId: "+activity.ID())
	}

	// RULE: A muted actor's plain DM, and MLS for a User the Domain bars from it, are accepted but
	// never stored (4B), so the sender cannot tell. Returning here also skips notifications and routing.
	userCanMLS := factory.Domain().Cached().UserCanMLS(user)

	if inbox_SuppressStorage(disposition, activity, userCanMLS) {
		return ctx.String(http.StatusOK, "")
	}

	// RULE: An actor delivers only its own posts. Another author's post is accepted and not stored.
	if inbox_IsForgedAuthor(activity) {
		return ctx.String(http.StatusOK, "")
	}

	// Load the activity's object once, so a post delivered as a link is judged by its content too
	object := activity.Object().LoadLink()

	// Judge the activity again, by its sender AND the post it delivers (author, hashtags)
	disposition, err = context.factory.Rule().ReceivedDisposition(context.session, context.user, activity, model.ObjectContent(object), time.Now().Unix())

	if err != nil {
		return derp.Wrap(err, location, "Checking inbound rules against the delivered content", activity.ActorID())
	}

	// RULE: someone else's post that this User's rules mute or block never enters the inbox, so it
	// makes no notification. It is still routed: a reply keeps its thread, a boost its count (R9),
	// and the newsfeed walk filters the post itself.
	if inbox_DropContent(disposition, activity) {

		if err := inboxRouter.Handle(context, activity); err != nil {
			return derp.Wrap(err, location, "Handling ActivityPub request")
		}

		return ctx.String(http.StatusOK, "")
	}

	// Save the activity to the actor's Inbox, stamped with its disposition
	if err := inbox_SaveActivity(context, activity, object, disposition); err != nil {
		return derp.Wrap(err, location, "Saving activity to inbox", "activityId: "+activity.ID())
	}

	// Create Notifications for this activity (mentions, replies, reactions).  This runs centrally,
	// regardless of Following state, because the per-type router handlers below intentionally drop
	// exactly the cases notifications care about.  A notification failure must NOT fail the inbox
	// request, so we report-and-continue.  FOLLOW notifications are the exception — see
	// inbox_follow_any.go (they fire after the Accept is sent).
	if err := context.factory.Notification().NotifyFromActivity(context.session, context.user, activity); err != nil {
		derp.Report(derp.Wrap(err, location, "Creating notifications for activity", activity.ID()))
	}

	// Route the activity to additional handlers to process side effects
	if err := inboxRouter.Handle(context, activity); err != nil {
		return derp.Wrap(err, location, "Handling ActivityPub request")
	}

	// Send the response to the client
	return ctx.String(http.StatusOK, "")
}

// inbox_IsDuplicateActivity checks if this activity has already been received and processed in the inbox
func inbox_IsDuplicateActivity(context Context, activity streams.Document) bool {
	return context.factory.Inbox().IsDuplicateActivity(context.session, context.user.UserID, activity.ID())
}

// inbox_ValidateActivity performs additional validation on activities received in the inbox, and
// returns the sender's disposition.
func inbox_ValidateActivity(context Context, activity streams.Document) (model.RuleDisposition, error) {

	const location = "handler.activitypub_user.inbox_ValidateActivity"

	// This runs after HTTP-signature verification and before the activity is saved or routed, so it is
	// the authoritative Stage-2 rule gate (D5/D17) on the VERIFIED actor. The disposition is computed
	// here ONCE and threaded forward through the rest of the pipeline.

	// Require that the Activity has a valid ActorID
	if actorID := activity.ActorID(); actorID == "" {
		return model.RuleDisposition{}, derp.BadRequest(location, "Activity must have an ActorID", "activityId: "+activity.ID())
	}

	// Require that the activity has a valid Type. A missing type reads as vocab.Unknown, never "".
	if activityType := activity.Type(); activityType == "" || activityType == vocab.Unknown {
		return model.RuleDisposition{}, derp.BadRequest(location, "Activity must have a Type", "activityId: "+activity.ID(), "actorId: "+activity.ActorID())
	}

	// NOTE: activitypub.ReceiveRequest has already bound the activity's id to its actor's origin
	// (D18), for every inbox. Cross-origin object references are legitimate and are bound separately
	// by the handlers that act on them (D19).

	// Compute the sender's disposition ONCE, for every type -- exceptions included -- so the gate
	// below, storage stamping, and the served labels all read the same answer (4B/4C).
	disposition, err := context.factory.Rule().ActorDisposition(context.session, context.user.UserID, activity, time.Now().Unix())

	// Stage 2 fails CLOSED (D17): a rules-query failure must not let blocked content through.
	if err != nil {
		return model.RuleDisposition{}, derp.Wrap(err, location, "Checking inbound rules against the verified actor", activity.ActorID())
	}

	// RULE: Blocks stop inbound content at the front door (R1) -- by WHO is talking (ACTOR/DOMAIN),
	// never by content, and MUTE never answers with an error (D5); content and MUTE are judged after
	// the object loads, and drop silently (inbox_DropContent). Exception-set types are verified but
	// handed to their per-type handler, never discarded here. Inline non-public MLS is NEVER dropped
	// (4B): it is accepted carrying this disposition, because a skipped ciphertext breaks the
	// conversation's epoch ratchet. The 401 is byte-and-status identical to a signature failure (D3)
	// so a blocked server cannot tell it was blocked (vs. a transient auth error).
	if disposition.IsBlocked() && !activitypub.IsWireGateException(activity.Type()) && !activity.IsMLSCreate() {
		return model.RuleDisposition{}, derp.Unauthorized(location, "Cannot validate received activity", activity.ActorID())
	}

	// All good so far...
	return disposition, nil
}

// inbox_SuppressStorage returns TRUE for activities that are accepted but never stored: a muted
// actor's plain (non-MLS) direct message, and MLS for a User the Domain does not allow to use it.
func inbox_SuppressStorage(disposition model.RuleDisposition, activity streams.Document, userCanMLS bool) bool {

	// The Create-only scope below is important: Likes and Undos usually carry no addressing at all
	// (so IsPublic is FALSE for them), and suppressing those would break muted-actor aggregates (R9)
	// and subtractive actions (D6).

	// RULE: MLS is never dropped for its sender (4B), only for a recipient the Domain bars from MLS.
	// A peer that saved this User's keys before the mode changed can still deliver ciphertext.
	if activity.IsMLSCreate() {
		return !userCanMLS
	}

	// Only MUTE suppresses storage: blocked non-MLS content never gets this far, and clean
	// content always stores
	if !disposition.IsMuted() {
		return false
	}

	// Only a Create (an actual message delivery) is suppressed
	if activity.Type() != vocab.ActivityTypeCreate {
		return false
	}

	// A public post goes on to inbox_DropContent, which drops it but still routes it
	if activity.IsPublic() {
		return false
	}

	// Muted + plain + private: accepted, never stored, never routed. Poof.
	return true
}

// inbox_IsForgedAuthor returns TRUE when a Create or Update has an inline object that names
// authors, and the activity's actor is not one of them.
func inbox_IsForgedAuthor(activity streams.Document) bool {

	switch activity.Type() {

	case vocab.ActivityTypeCreate, vocab.ActivityTypeUpdate:

	// RULE: An Announce, a Like, or a Delete legitimately names another author's object
	default:
		return false
	}

	// A linked object is not read here, because reading it would fetch it
	object := activity.Object()

	if !object.IsMap() {
		return false
	}

	// RULE: An actor document has no author, and an Update of one is the actor's own
	authors := object.AttributedTo().IDs()

	if len(authors) == 0 {
		return false
	}

	return authors.NotContains(activity.ActorID())
}

// inbox_DropContent returns TRUE when someone else's post (a Create, Update, or Announce) is muted or
// blocked for this User, by its sender or by its content. It is accepted but never stored.
func inbox_DropContent(disposition model.RuleDisposition, activity streams.Document) bool {

	if !disposition.IsFiltered() {
		return false
	}

	// RULE: MLS is never dropped for its sender (4B), because a skipped ciphertext breaks the epoch
	if activity.IsMLSCreate() {
		return false
	}

	// RULE: only content is dropped. Likes, Undos, and Deletes carry the aggregates (R9) and
	// retractions (D6) that a muted sender still owns.
	switch activity.Type() {
	case vocab.ActivityTypeCreate, vocab.ActivityTypeUpdate, vocab.ActivityTypeAnnounce:
		return true
	}

	return false
}

// inbox_SaveActivity saves a received activity into the target User's inbox, stamped with its
// disposition. `object` is the activity's object, already loaded by the caller.
func inbox_SaveActivity(context Context, activity, object streams.Document, disposition model.RuleDisposition) error {

	const location = "handler.activitypub_user.inbox_SaveActivity"

	// The stamp is what makes stored rows self-describing (4C).

	// RULE: Create a default id for the activity if none is provided
	if activity.ID() == "" {
		activity.SetID("uri:uuid:" + primitive.NewObjectID().Hex())
	}

	// Build the InboxActivity record from the received activity
	inboxService := context.factory.Inbox()
	inboxActivity := model.NewInboxActivity()
	inboxActivity.UserID = context.user.UserID
	inboxActivity.ActorID = activity.ActorID()
	inboxActivity.ActivityID = activity.ID()
	inboxActivity.Context = activity.Context()
	inboxActivity.ActivityType = activity.Type()
	inboxActivity.ObjectType = object.Type()
	inboxActivity.ObjectID = inbox_ObjectID(activity, object)
	inboxActivity.MediaType = object.MediaType()
	inboxActivity.ReceivedDate = time.Now().UnixMilli()
	inboxActivity.RawActivity = activity.Map()
	inboxActivity.IsPublic = activity.IsPublic()
	inboxActivity.Disposition = disposition

	// IsDirect is not set here. Inbox.Save computes it for every writer, after it strips blind recipients.

	// PublishedDate is stored in MILLISECONDS (see model.InboxActivity and the outbox2 write path),
	// so use UnixMilli — .Unix() here would store seconds and sort this activity ~1000x too early.
	if publishedDate := activity.Published(); !publishedDate.IsZero() {
		inboxActivity.PublishedDate = publishedDate.UnixMilli()
	} else {
		inboxActivity.PublishedDate = time.Now().UnixMilli()
	}

	// Save the Activity to the User's Inbox
	if err := inboxService.Save(context.session, &inboxActivity, ""); err != nil {
		return derp.Wrap(err, location, "Saving activity to inbox", "userId: "+context.user.UserID.Hex(), "activityId: "+inboxActivity.ActivityID)
	}

	// Suxxess
	return nil
}

// inbox_ObjectID returns the id of an activity's object, falling back to the id that the activity
// names when the object itself could not be loaded.
func inbox_ObjectID(activity streams.Document, object streams.Document) string {

	if objectID := object.ID(); objectID != "" {
		return objectID
	}

	return activity.Object().ID()
}
