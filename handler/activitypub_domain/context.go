package activitypub_domain

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/outbox"
	"github.com/benpate/data"
)

// Context includes all of the necessary objects to handle an ActivityPub request
type Context struct {
	factory *service.Factory
	session data.Session
}

// ActivityPubActor returns the Actor that owns this Domain search inbox
func (context Context) ActivityPubActor() (outbox.Actor, error) {
	return context.factory.SearchDomain().ActivityPubActor(context.session)
}
