package consumer

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
)

// ReceiveActivityPubSharedInbox processes one activity that a relay delivered to the Application
// actor's inbox.  It is a stub: it reads nothing, and keeps nothing.
func ReceiveActivityPubSharedInbox(_ *service.Factory, _ data.Session, _ mapof.Any) queue.Result {

	// The arguments are "sender", the actor that signed the delivery, and "activity", the
	// activity as it arrived.  Only the delivery's HTTP signature has been verified.

	// The inbox has already confirmed that "sender" is a relay this domain follows, before it
	// queued the task.  This will change once we implement a real shared inbox.

	// TODO: Validate server-wide rules: Blocks, Mutes, Labels should be applied here.  Relayed
	// messages from Blocked and Muted actors can be dropped unceremoniously,
	// returning a queue.Success() without adding anything to the database.

	// TODO: Scan the content for tags, and add them to the list of known tags.

	// TODO: Search for local users who should create or update an inbox item or a
	// newsfeed post, based on the tags they follow, or on other permissions.

	// Nothing to see here.  Move along.
	return queue.Success()
}
