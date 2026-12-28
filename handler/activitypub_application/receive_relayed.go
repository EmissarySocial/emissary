package activitypub_application

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
)

// queueRelayed queues (post-commit) an activity that a relay delivered, for the shared-inbox
// consumer.  It keeps nothing from a sender that is not a relay this domain follows.
func queueRelayed(context Context, activity streams.Document) error {

	const location = "handler.activitypub_application.queueRelayed"

	// RULE: Only a relay that accepted this domain's Follow.  Anyone can sign a delivery, so
	// this is checked before anything is written.  The caller answers 202 either way.
	isFollowed, err := context.factory.Relay().IsAccepted(context.session, context.senderID)

	if err != nil {
		return derp.Wrap(err, location, "Checking relay", context.senderID)
	}

	if !isFollowed {
		return nil
	}

	// RULE: "hostname" routes the task to this domain.  "sender" is the actor that signed the
	// delivery, which is the relay, and not the actor that the activity names.
	postcommit.Publish(
		context.session,
		context.factory.Queue(),
		service.TaskReceiveSharedInbox,
		mapof.Any{
			"hostname": context.factory.Hostname(),
			"sender":   context.senderID,
			"activity": activity.Value(),
		},
	)

	// Into the queue you go
	return nil
}
