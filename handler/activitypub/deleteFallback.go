package activitypub

import (
	"net/http"

	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/validator"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
)

// DeleteFallback is a hannibal router.Validator, placed after the signature check, that accepts a
// relevant Delete whose signature could not be checked, and queues a task that asks its origin.
type DeleteFallback struct {
	factory *service.Factory // The Domain that the task runs for
	session data.Session     // The request's session, so the task is published after it commits
}

// NewDeleteFallback returns a DeleteFallback bound to a Domain and the request's session
func NewDeleteFallback(factory *service.Factory, session data.Session) DeleteFallback {
	return DeleteFallback{
		factory: factory,
		session: session,
	}
}

// Validate returns ResultAccepted for a Delete, after queuing its unverified task, and ResultUnknown
// for anything else.
func (v DeleteFallback) Validate(_ *http.Request, document *streams.Document) validator.Result {

	// The signature check stops the chain on a valid or a forged signature, so a Delete reaches
	// this point only when it was unsigned, or its key could not be found. Most often, the key's
	// account is the one that was deleted.
	if document.Type() != vocab.ActivityTypeDelete {
		return validator.ResultUnknown
	}

	// NILCHECK: Without a Domain, nothing can be queued, so the chain refuses the Delete
	if v.factory == nil {
		return validator.ResultUnknown
	}

	// RULE: The task asks the origin later, so a slow server does not keep this request waiting
	queueDelete(v.factory, v.session, *document, false)

	return validator.ResultAccepted
}
