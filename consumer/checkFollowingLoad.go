package consumer

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// CheckFollowingLoad restarts the load of one Following that is still LOADING ten minutes after
// it began, and recounts its Folder
func CheckFollowingLoad(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {

	const location = "consumer.CheckFollowingLoad"

	// Parse the UserID
	userID, err := primitive.ObjectIDFromHex(args.GetString("userId"))

	if err != nil {
		return queue.Failure(derp.Wrap(err, location, "Parsing userID", args))
	}

	// Parse the FollowingID
	followingID, err := primitive.ObjectIDFromHex(args.GetString("followingId"))

	if err != nil {
		return queue.Failure(derp.Wrap(err, location, "Parsing followingID", args))
	}

	// Restart the load that queued this check, if it is still running
	if err := factory.Following().CheckLoad(session, userID, followingID, args.GetInt64("loadStarted")); err != nil {
		return queue.Error(derp.Wrap(err, location, "Checking Following load", followingID))
	}

	// Have you tried turning it off and on again?
	return queue.Success()
}
