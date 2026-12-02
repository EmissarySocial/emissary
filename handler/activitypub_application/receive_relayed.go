package activitypub_application

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/rosetta/mapof"
)

// queueRelayed queues (post-commit) an activity that a relay delivered, for the shared-inbox
// consumer.  Only the sender is verified: nothing has checked the activity itself.
func queueRelayed(context Context, activity streams.Document) {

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
}
