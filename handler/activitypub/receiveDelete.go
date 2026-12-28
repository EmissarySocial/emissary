package activitypub

import (
	"net/http"

	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
)

// ReceiveDelete queues the removal of what a verified Delete names. It returns http.StatusAccepted
// for a Delete, and 0 for any other activity.
func ReceiveDelete(factory *service.Factory, session data.Session, activity streams.Document) int {

	// Only a Delete is handled here
	if activity.Type() != vocab.ActivityTypeDelete {
		return 0
	}

	// The queued task checks that the signer owns what it deletes
	queueDelete(factory, session, activity, true)

	// Hasta la vista, baby
	return http.StatusAccepted
}
