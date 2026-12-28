package consumer

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/proof"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
)

// ReceiveActivityPubSharedInbox processes one activity that a relay delivered to the Application
// actor's inbox.  It proves who wrote the activity, and so far keeps nothing.
func ReceiveActivityPubSharedInbox(factory *service.Factory, _ data.Session, args mapof.Any) queue.Result {

	const location = "consumer.ReceiveActivityPubSharedInbox"

	// The arguments are "sender", the relay that signed the delivery, and "activity", the
	// activity as it arrived.  The inbox confirmed that this domain follows the relay.
	value := args.GetMap("activity")

	if len(value) == 0 {
		return queue.Success()
	}

	activity := streams.NewDocument(value, streams.WithClient(factory.ActivityStream().AppClient()))

	authorID, err := relayedAuthor(activity)

	// RULE: A relay can forward anything, so an activity without a good proof is dropped
	// quietly, and only a failure that may pass is tried again
	if err != nil {

		if isTooMany, delay := derp.IsTooManyRequests(err); isTooMany {
			return queue.Requeue(delay)
		}

		if derp.IsClientError(err) {
			return queue.Success()
		}

		return queue.Error(derp.Wrap(err, location, "Verifying integrity proof", activity.ID()))
	}

	// TODO(Ben): Apply the server-wide rules to authorID and to "sender".  An activity from a
	// blocked or muted actor, or through a relay on a blocked domain, is dropped here.
	_ = authorID

	// TODO(Ben): Scan the content for tags, and add them to the list of known tags.

	// TODO(Ben): Find the local users who should get an inbox item or a newsfeed post for this
	// activity, from the tags they follow or from other permissions.

	// Nothing to see here.  Move along.
	return queue.Success()
}

// relayedAuthor returns the actor that wrote a forwarded activity, as its integrity proof shows.
// The relay's HTTP signature says only who delivered it, so an activity with no proof has no author.
func relayedAuthor(activity streams.Document) (string, error) {

	const location = "consumer.relayedAuthor"

	// RULE: The error names the activity, and never carries it
	authorID, err := proof.Verify(activity)

	if err != nil {
		return "", derp.Wrap(err, location, "Verifying integrity proof", activity.ID())
	}

	return authorID, nil
}
