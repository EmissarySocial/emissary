package activitypub

import (
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
)

// IsForgedAuthor returns TRUE when a Create or Update has an inline object that names
// authors, and the activity's actor is not one of them.
func IsForgedAuthor(activity streams.Document) bool {

	switch activity.Type() {

	case vocab.ActivityTypeCreate, vocab.ActivityTypeUpdate:

	// RULE: An Announce, a Like, or a Delete legitimately names another author's object
	default:
		return false
	}

	// A linked object is not read here, because reading it would fetch it
	object := activity.Object()

	if !object.IsMap() {
		return false
	}

	// RULE: An actor document has no author, and an Update of one is the actor's own
	authors := object.AttributedTo().IDs()

	if len(authors) == 0 {
		return false
	}

	return authors.NotContains(activity.ActorID())
}
