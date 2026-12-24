package consumer

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
)

// ReceiveActivityPubDelete drains tasks stored under a name that nothing publishes any more.
// It does nothing, and reports success.
func ReceiveActivityPubDelete(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {

	// Such Rizzler
	return queue.Success()
}
