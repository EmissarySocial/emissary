package activitypub_stream

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/outbox"
	"github.com/EmissarySocial/hannibal/router"
	"github.com/benpate/data"
)

// streamRouter defines the package-level router for stream/ActivityPub requests
var streamRouter = router.New[Context]()

// Context includes all of the necessary objects to handle an ActivityPub request
type Context struct {
	factory     *service.Factory
	session     data.Session
	stream      *model.Stream
	actor       *model.StreamActor
	disposition model.RuleDisposition // The verified sender's standing under the admin's rules
}

// ActivityPubActor returns the Actor that owns this Stream inbox
func (context Context) ActivityPubActor() (outbox.Actor, error) {

	return context.factory.Stream().ActivityPubActor(context.session, context.stream.StreamID)
}
