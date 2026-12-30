package activitypub

import (
	"net/http"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/assanitizer"
	"github.com/EmissarySocial/hannibal/router"
	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/validator"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Received is an inbound activity that passed the checks every inbox shares
type Received struct {
	Activity    streams.Document      // The verified, sanitized activity. Empty when StatusCode is set.
	Disposition model.RuleDisposition // The verified sender's standing under the inbox owner's rules
	StatusCode  int                   // When above zero, the inbox answers with this status and does nothing else
}

// ReceiveRequest parses an inbound ActivityPub request through the canonical inbox validator chain, then
// runs the checks every inbox shares. Pass NilObjectID as userID for admin-tier inboxes.
func ReceiveRequest(factory *service.Factory, session data.Session, request *http.Request, client streams.Client, userID primitive.ObjectID) (Received, error) {

	const location = "handler.activitypub.ReceiveRequest"

	// NILCHECK: The keys and the rules both come from the Domain
	if factory == nil {
		return Received{}, derp.Internal(location, "Factory must not be nil")
	}

	// RULE: Keys are always found through Emissary's own client stack. hannibal fetches them itself,
	// outside that stack, when its finder is nil (BUG-19), and the refresh travels with them (BUG-22).
	return receiveRequest(factory, session, request, client, factory.ActivityStream(), factory.Rule(), userID)
}

// receiveRequest is ReceiveRequest with its key finder, rule checker, and router options supplied by
// the caller, so tests can replace each one.  This private function is split from ReceiveRequest so that
// we can test the internals correctly.
func receiveRequest(factory *service.Factory, session data.Session, request *http.Request, client streams.Client, keys PublicKeyProvider, checker RuleChecker, userID primitive.ObjectID, options ...router.Option) (Received, error) { // NOSONAR

	const location = "handler.activitypub.receiveRequest"

	// RULE: The block gate runs before the signature check, so a blocked origin's key is never fetched,
	// and so does the Delete relevance check, so a Delete that names nothing costs no key fetch. A
	// relevant Delete whose key is gone is queued by the fallback (DELETE-FLOOD.md §1.5).
	validators := router.WithValidators(
		NewRuleValidator(checker, session, userID),
		NewDeleteRelevance(factory, session, userID),
		validator.NewHTTPSig(
			keys.PublicKeyFinder,
			sigs.WithRefreshKey(keys.RefreshPublicKey),
			sigs.WithHostname(keys.RequestHostname(request)),
		),
		NewDeleteFallback(factory, session),
	)

	// The validator chain goes FIRST: WithValidators replaces the chain wholesale, and a caller option that
	// patches the HTTPSig entry in place would be lost if it came before
	options = prepend(validators, options...)

	// Receive and parse the activity
	activity, status, err := router.ReceiveRequest(request, client, options...)

	if err != nil {
		return Received{}, derp.Wrap(err, location, "Receiving ActivityPub request")
	}

	// A validator took the activity for later work, so there is nothing here to check or clean
	if status == router.StatusAccepted {
		return Received{StatusCode: http.StatusAccepted}, nil
	}

	// RULE: An activity's id must share its actor's origin (D18). This closes the dedup-poisoning
	// primitive where an attacker pre-registers a victim's future activity id, and keeps a delivery
	// from filing itself under another host's id in the shared cache (BUG-223). A missing id cannot
	// poison, so it is exempt: the user inbox mints a local one, and the cache declines to store it.
	if activity.ID() != "" {
		if !activity.IsSameOrigin(activity.ActorID()) {
			return Received{}, derp.Unauthorized(location, "Activity id must share the actor's origin", activity.ActorID(), activity.ID())
		}
	}

	// RULE: reserved "emissary:" properties are server-generated only, so inbound ones are
	// forgeries (fake moderation marks, fake trust annotations). Strip them here, before the
	// activity can reach storage, caches, notifications, or SSE payloads.
	assanitizer.Strip(activity.Value(), model.NamespaceEmissary)

	// A request that passed validation proves that its host is running again
	if factory != nil {
		factory.ReviveHost(activity.ActorID())
	}

	// RULE: An activity names its actor and its type. hannibal reports a missing type as "Unknown".
	if activity.ActorID() == "" {
		return Received{}, derp.BadRequest(location, "Activity must have an actor", "activityId: "+activity.ID())
	}

	if activityType := activity.Type(); (activityType == "") || (activityType == vocab.Unknown) {
		return Received{}, derp.BadRequest(location, "Activity must have a type", "activityId: "+activity.ID(), "actorId: "+activity.ActorID())
	}

	// Judge the verified sender once, for every inbox, and hand the answer to the steps that follow
	disposition, err := senderDisposition(checker, session, userID, activity)

	if err != nil {
		return Received{}, derp.Wrap(err, location, "Checking inbound rules against the verified actor", activity.ActorID())
	}

	// RULE: An actor delivers only its own posts. Another author's post is accepted and dropped.
	if IsForgedAuthor(activity) {
		return Received{StatusCode: http.StatusAccepted}, nil
	}

	// RULE: A reaction is cached whole, under an id that is bound only to its actor's origin. One that
	// would read as a neighbor's actor or key is accepted and dropped.
	if IsForgedIdentity(activity) {
		return Received{StatusCode: http.StatusAccepted}, nil
	}

	// So fresh and so clean, clean.
	return Received{Activity: activity, Disposition: disposition}, nil
}

// senderDisposition is Stage 2 of the block gate: it judges the verified actor by the inbox owner's
// rules, failing CLOSED, and refuses a blocked actor with the same 401 as a bad signature (D3).
func senderDisposition(checker RuleChecker, session data.Session, userID primitive.ObjectID, activity streams.Document) (model.RuleDisposition, error) {

	const location = "handler.activitypub.senderDisposition"

	// RULE: Stage 2 fails CLOSED (D17), so a rules failure cannot let blocked content through
	disposition, err := checker.DispositionForKeys(session, userID, model.ActorMatchKeys(activity.ActorID()), time.Now().Unix())

	if err != nil {
		return model.RuleDisposition{}, derp.Wrap(err, location, "Loading rules", activity.ActorID())
	}

	// RULE: Blocks stop content by WHO is talking, never by content, and MUTE never answers with an
	// error (D5). The exception set is handed to its handler, and inline non-public MLS is never
	// dropped (4B), because a skipped ciphertext breaks the conversation's epoch ratchet.
	if disposition.IsBlocked() && !IsWireGateException(activity.Type()) && !activity.IsMLSCreate() {
		return model.RuleDisposition{}, derp.Unauthorized(location, "Cannot validate received activity", activity.ActorID())
	}

	return disposition, nil
}
