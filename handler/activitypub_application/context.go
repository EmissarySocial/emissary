package activitypub_application

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/hannibal/outbox"
)

// Context includes all of the necessary objects to handle an ActivityPub request
type Context struct {
	factory  *service.Factory
	session  data.Session
	senderID string // The actor that signed this delivery, once its signature is verified
}

// ActivityPubActor returns the Actor that owns this Application inbox
func (context Context) ActivityPubActor() (outbox.Actor, error) {
	return context.factory.Domain().ActivityPubActor(context.session)
}
