package activitypub

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
)

// deleteAccountDelayHours is how long an account's removal waits, so the copies of its Delete sent to
// each inbox collapse into one task
const deleteAccountDelayHours = 1

// queueDelete publishes the task that removes what a Delete names, after the request's transaction
// commits. Pass verified when the Delete's signature was checked.
func queueDelete(factory *service.Factory, session data.Session, activity streams.Document, verified bool) {

	actorID := activity.ActorID()
	objectID := activity.Object().ID()
	hostname := factory.Hostname()

	// RULE: A Delete that names no object removes nothing
	if objectID == "" {
		return
	}

	// An account's Delete of itself removes the account
	if actorID == objectID {
		postcommit.Publish(session, factory.Queue(), service.TaskReceiveDeleteAccount,
			mapof.Any{
				"hostname": hostname,
				"actorId":  actorID,
				"verified": verified,
			},
			queue.WithDelayHours(deleteAccountDelayHours),
			queue.WithSignature(service.TaskReceiveDeleteAccount+":"+hostname+":"+actorID),
		)
		return
	}

	// Any other Delete removes its object, at once
	postcommit.Publish(session, factory.Queue(), service.TaskReceiveDeleteObject,
		mapof.Any{
			"hostname": hostname,
			"actorId":  actorID,
			"objectId": objectID,
			"verified": verified,
		},
		queue.WithSignature(service.TaskReceiveDeleteObject+":"+hostname+":"+objectID),
	)
}
