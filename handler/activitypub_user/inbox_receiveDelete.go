package activitypub_user

import (
	"github.com/EmissarySocial/emissary/handler/activitypub"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
)

// inbox_ReceiveDelete stores a verified Delete and queues its removal without loading its object. It
// returns 0 for any other activity, and for a Delete of a reaction, which the router undoes.
func inbox_ReceiveDelete(context Context, activity streams.Document, disposition model.RuleDisposition) (int, error) {

	const location = "handler.activitypub_user.inbox_ReceiveDelete"

	// Only a Delete is handled here
	if activity.Type() != vocab.ActivityTypeDelete {
		return 0, nil
	}

	// RULE: A Delete of an inline Like, Dislike, or Announce goes on to inboxUndoLike, which corrects
	// the post's counts. IsMap comes first, because reading a bare URL's type fetches it.
	object := activity.Object()

	if object.IsMap() && inbox_IsReaction(object.Type()) {
		return 0, nil
	}

	// Store the Delete with its object as written, because the object is usually gone. The stored row
	// is how the User's conversations learn that a direct message was deleted.
	stored := streams.NilDocument()

	if object.IsMap() {
		stored = object
	}

	if err := inbox_SaveActivity(context, activity, stored, disposition); err != nil {
		return 0, derp.Wrap(err, location, "Saving Delete to inbox", "activityId: "+activity.ID())
	}

	// RULE: Notifications are not removed here. The queued task removes them once it has confirmed
	// that the signer owns what it deletes.
	return activitypub.ReceiveDelete(context.factory, context.session, activity), nil
}

// inbox_IsReaction returns TRUE for the activity types that a Delete undoes as a reaction
func inbox_IsReaction(objectType string) bool {

	switch objectType {
	case vocab.ActivityTypeLike, vocab.ActivityTypeDislike, vocab.ActivityTypeAnnounce:
		return true
	}

	return false
}
