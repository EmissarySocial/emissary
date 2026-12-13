package consumer

import (
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// UserConnectionConnect installs a User's connection at its remote service, or removes it,
// after the settings form saves it
func UserConnectionConnect(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {

	const location = "consumer.UserConnectionConnect"

	userConnectionID, err := primitive.ObjectIDFromHex(args.GetString("userConnectionId"))

	if err != nil {
		return queue.Failure(derp.Wrap(err, location, "Invalid userConnectionId", args))
	}

	// The service records every answer the User can act on, so an error here is one to retry
	if err := factory.UserConnection().Connect(session, userConnectionID); err != nil {
		return requeue(derp.Wrap(err, location, "Connecting UserConnection", args))
	}

	return queue.Success()
}
