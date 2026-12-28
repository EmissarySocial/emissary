package activitypub_search

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/outbox"
	"github.com/benpate/data"
)

// Context includes all of the necessary objects to handle an ActivityPub request
type Context struct {
	factory     *service.Factory
	session     data.Session
	searchQuery *model.SearchQuery
}

// ActivityPubActor returns the Actor that owns this SearchQuery inbox
func (context Context) ActivityPubActor() (outbox.Actor, error) {
	searchQueryService := context.factory.SearchQuery()
	return searchQueryService.ActivityPubActor(context.session, context.searchQuery.SearchQueryID)
}
