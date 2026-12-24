package activitypub_search

import (
	"net/http"

	"github.com/EmissarySocial/emissary/handler/activitypub"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// PostInbox receives an inbound ActivityPub activity in a SearchQuery's inbox, verifies it, and
// routes it to the matching handler.
func PostInbox(ctx *steranko.Context, factory *service.Factory, session data.Session, searchQuery *model.SearchQuery) error {

	const location = "handler.activitypub_search.PostInbox"

	// Get an ActivityStream service for the Search Domain
	client := factory.ActivityStream().SearchDomainClient()

	// Create a new request context for the ActivityPub router
	context := Context{
		factory:     factory,
		session:     session,
		searchQuery: searchQuery,
	}

	// Retrieve the activity through the canonical inbox receive funnel (Stage-1 validators + the
	// reserved-namespace sanitizer) -- Stage 1 of the block gate (D5). The owner is NilObjectID
	// (admin-tier rules) -- NOT searchQuery.SearchQueryID, which is a SearchQuery id, not a UserID;
	// passing it would scope the gate to a nonexistent user's rules and silently disable admin
	// blocking here. The verifier keeps signature verification inside Emissary's client stack (BUG-19).
	received, err := activitypub.ReceiveRequest(factory, session, ctx.Request(), client, primitive.NilObjectID)

	if err != nil {
		return derp.Wrap(err, location, "Receiving ActivityPub request")
	}

	// A shared check answered the sender, so nothing more happens here
	if received.StatusCode > 0 {
		return ctx.NoContent(received.StatusCode)
	}

	activity := received.Activity

	// RULE: A Delete is queued before the router, which would fetch the deleted object to route it
	if statusCode := activitypub.ReceiveDelete(factory, session, activity); statusCode > 0 {
		return ctx.NoContent(statusCode)
	}

	// Route the activity to the appropriate handler
	if err := inboxRouter.Handle(context, activity); err != nil {
		return derp.Wrap(err, location, "Handling ActivityPub request")
	}

	// Send the response to the client
	return ctx.String(http.StatusOK, "")
}
