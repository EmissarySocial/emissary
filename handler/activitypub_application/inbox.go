package activitypub_application

import (
	"net/http"

	"github.com/EmissarySocial/emissary/handler/activitypub"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// PostInbox receives an inbound ActivityPub activity in the application-level inbox, and
// verifies who delivered it.  The sender's own activity is routed, and anyone else's is queued.
func PostInbox(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.activitypub_application.PostInbox"

	// Get an ActivityStream service for the Application actor
	activityService := factory.ActivityStream()
	client := activityService.AppClient()

	// Retrieve the activity and the actor that signed its delivery, which need not be the
	// activity's own actor
	activity, senderID, err := activitypub.ReceiveSigned(ctx.Request(), client, activityService)

	if err != nil {
		return derp.Wrap(err, location, "Receiving ActivityPub request")
	}

	// Create a new request context for the ActivityPub router
	context := Context{
		factory:  factory,
		session:  session,
		senderID: senderID,
	}

	// A request that passed validation proves that its host is running again
	factory.ReviveHost(senderID)

	// RULE: A relay signs other actors' posts with its own key.  An activity whose actor is not
	// its sender is one of those, and is queued without being routed.
	if senderID != activity.ActorID() {

		if err := queueRelayed(context, activity); err != nil {
			return derp.Wrap(err, location, "Queueing relayed activity")
		}

		return ctx.NoContent(http.StatusAccepted)
	}

	// RULE: A blocked actor's activity is dropped before the router runs, because the router
	// loads the activity's object.
	blocked, err := factory.Rule().IsActorBlocked(session, primitive.NilObjectID, activity)

	if err != nil {
		return derp.Wrap(err, location, "Checking server rules", senderID)
	}

	// RULE: The answer is the same 202 that everyone gets, so the block is not revealed
	if blocked {
		return ctx.NoContent(http.StatusAccepted)
	}

	// Route the activity to the appropriate handler
	if err := inboxRouter.Handle(context, activity); err != nil {
		return derp.Wrap(err, location, "Handling ActivityPub request")
	}

	// Send the response to the client
	return ctx.NoContent(http.StatusAccepted)
}
