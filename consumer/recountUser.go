package consumer

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// RecountUser recounts one User's Followers, Followings, and Rules, after the transaction that
// changed them has committed
func RecountUser(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {

	const location = "consumer.RecountUser"

	// Parse the UserID
	userID, err := primitive.ObjectIDFromHex(args.GetString("userId"))

	if err != nil {
		return queue.Failure(derp.Wrap(err, location, "Parsing userID", args))
	}

	// RULE: Release the signature before the transaction's first read.  This task keeps its row
	// until it ends, so a follow committed while it counts could not queue the next recount.
	// A failure is only reported, because a queue with no storage has no signatures to release.
	if q := factory.Queue(); q != nil {
		if err := q.Delete(service.RecountUserSignature(userID)); err != nil {
			derp.Report(derp.Wrap(err, location, "Releasing the task's signature", userID))
		}
	}

	// Count everything, and store the numbers
	if err := factory.User().Recount(session, userID); err != nil {
		return queue.Error(derp.Wrap(err, location, "Recounting User", userID))
	}

	// Stop the count!
	return queue.Success()
}
