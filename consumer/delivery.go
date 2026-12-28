package consumer

import (
	"context"

	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/delivery"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Delivery runs one task of hannibal's delivery pipeline (a fan-out or a single send) for the
// domain of the actor that sent the activity
func Delivery(serverFactory ServerFactory, task queue.Task) queue.Result {

	return WithFactory(serverFactory, task.Arguments, func(factory *service.Factory, args mapof.Any) queue.Result {

		const location = "consumer.Delivery"

		// RULE: A plain session, deliberately NOT a transaction. A send makes an HTTP request, and
		// a fan-out can outlast MongoDB's limit on a transaction. Neither writes to this database.
		session, err := factory.Server().Session(context.Background())

		if err != nil {
			return queue.Error(derp.Wrap(err, location, "Opening database session"))
		}

		defer session.Close()

		// The pipeline is built for this one task, bound to the actor that the task names
		pipeline := factory.Outbox2().Pipeline(session, args.GetString("actor"), serverFactory.AllowPrivateIPs())

		return delivery.Consumer(pipeline).Run(task)
	})
}

// Outbox2Email emails one activity to one email Follower
func Outbox2Email(factory *service.Factory, args mapof.Any) queue.Result {
	return outbox2Email(factory.Server(), factory.Outbox2(), args)
}

// sessionOpener opens a database session, as a domain's database server does
type sessionOpener interface {
	Session(ctx context.Context) (data.Session, error)
}

// emailSender emails one activity to one email Follower on behalf of a local actor, as Outbox2 does
type emailSender interface {
	SendEmail(session data.Session, actorURL string, followerID primitive.ObjectID, activity mapof.Any) error
	SendEmailToAddress(session data.Session, actorURL string, address string, activity mapof.Any) error
}

// outbox2Email runs one Outbox2-Email task against the provided database and sender
func outbox2Email(server sessionOpener, sender emailSender, args mapof.Any) queue.Result {

	const location = "consumer.outbox2Email"

	activityID := "activityId: " + args.GetString("activityId")
	address := args.GetString("address")

	// An unparseable followerId leaves the ID zero, which the RULE below refuses
	followerID, _ := primitive.ObjectIDFromHex(args.GetString("followerId"))

	// RULE: A task that names no Follower can never succeed. A task queued before BUG-372
	// names an address instead, and is still sent (LEGACY).
	if followerID.IsZero() && address == "" {
		return queue.Failure(derp.BadRequest(location, "Task names no valid Follower", activityID))
	}

	// RULE: A plain session, deliberately NOT a transaction, because sending email is a network call
	session, err := server.Session(context.Background())

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Opening database session"))
	}

	defer session.Close()

	actorURL := args.GetString("actor")
	activity := args.GetMap("activity")

	// Send to the Follower that the task names
	if !followerID.IsZero() {

		if err := sender.SendEmail(session, actorURL, followerID, activity); err != nil {
			return queue.Error(derp.Wrap(err, location, "Sending email", activityID))
		}

		return queue.Success()
	}

	// LEGACY: a task queued before BUG-372 names an address instead of a Follower.
	// Remove this branch once no stored Outbox2-Email task carries an "address".
	if err := sender.SendEmailToAddress(session, actorURL, address, activity); err != nil {
		return queue.Error(derp.Wrap(err, location, "Sending email", activityID))
	}

	return queue.Success()
}
