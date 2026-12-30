package consumer

import (
	"context"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/sender"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/rs/zerolog/log"
)

// WithFactory wraps a consumer function, and uses the "hostname" argument to inject a Factory object into the function signature.
func WithFactory(serverFactory ServerFactory, args mapof.Any, handler func(factory *service.Factory, args mapof.Any) queue.Result) queue.Result {

	const location = "consumer.WithFactory"

	// Get the hostname argument from the map (tries "hostname" first, then legacy "host", then "actor")
	hostname := getHostnameFromArgs(args)

	if hostname == "" {
		// If we don't have a hostname, we'll never be able to run this task, so hard fail.
		// RULE: The error names the arguments, never their values, which can hold a whole activity
		return queue.Failure(derp.Internal(location, "Missing 'hostname' argument", args.Keys()))
	}

	// Load the factory
	factory, err := serverFactory.ByHostname(hostname)

	if err != nil {
		// If we can't load the factory, maybe we can in the future, so try again.
		return queue.Error(derp.Wrap(err, location, "Invalid 'hostname' argument.", hostname))
	}

	return handler(factory, args)
}

// WithFollowing wraps a consumer function, using the "userId" and "followingId" arguments to load a Following object from the database.
func WithFollowing(serverFactory ServerFactory, args mapof.Any, handler func(*service.Factory, data.Session, *model.User, *model.Following, mapof.Any) queue.Result) queue.Result {

	const location = "consumer.WithFollowing"

	return WithUser(serverFactory, args, func(factory *service.Factory, session data.Session, user *model.User, args mapof.Any) queue.Result {

		// Collect arguments
		followingService := factory.Following()
		following := model.NewFollowing()
		followingToken := args.GetString("followingId")

		// Load the Following record
		if err := followingService.LoadByToken(session, user.UserID, followingToken, &following); err != nil {
			return queue.Error(derp.Wrap(err, location, "Cannot load following", user.UserID, followingToken))
		}

		return handler(factory, session, user, &following, args)
	})
}

// WithImport wraps a consumer function, using the "streamId" argument to load a Import object from the database.
func WithImport(serverFactory ServerFactory, args mapof.Any, handler func(*service.Factory, data.Session, *model.User, *model.Import, mapof.Any) queue.Result) queue.Result {

	return WithUser(serverFactory, args, func(factory *service.Factory, session data.Session, user *model.User, args mapof.Any) queue.Result {

		// Collect arguments
		importService := factory.Import()
		record := model.NewImport()
		importToken := args.GetString("importId")

		// Load the Import record
		if err := importService.LoadByToken(session, user.UserID, importToken, &record); err != nil {
			return importLoadResult(err, importToken)
		}

		return handler(factory, session, user, &record, args)
	})
}

// importLoadResult ends the task quietly when its Import is gone, and retries any other failure
func importLoadResult(err error, importToken string) queue.Result {

	const location = "consumer.importLoadResult"

	// An undo or a cancel deleted the Import, so no retry can ever find it
	if derp.IsNotFound(err) {
		log.Debug().Str("location", location).Str("importId", importToken).Msg("Import no longer exists, so its task ends")
		return queue.Success()
	}

	return queue.Error(derp.Wrap(err, location, "Cannot load import", importToken))
}

// WithSender wraps a consumer function, providing a hannibale Sender service to the handler
func WithSender(serverFactory ServerFactory, args mapof.Any, handler func(sender.Sender, mapof.Any) queue.Result) queue.Result {

	return WithSession(serverFactory, args, func(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {

		// RULE: Recipient resolution filters through the SENDING actor's block rules (R4). Both
		// task shapes carry the sender under "actor" -- the raw activity's own property for
		// SendToAllRecipients, the explicit argument for SendToSingleRecipient (where the locator
		// only signs, so the binding is inert but harmless).
		locator := factory.SendLocator(session).BoundToSender(args.GetString(vocab.PropertyActor))

		// Create a new Sender. AllowPrivateIPs is normally FALSE (remote's SSRF guard
		// stays active); it is enabled only for local/dev federation between machines
		// on a private network.
		sender := sender.New(
			locator,
			factory.Queue(),
			sender.AllowPrivateIPs(serverFactory.AllowPrivateIPs()),
		)

		// Pass to the handler
		return handler(sender, args)
	})
}

// WithSession wraps a queue consumer function, and creates new database transaction that is passed to the wrapped handler
func WithSession(serverFactory ServerFactory, args mapof.Any, handler func(factory *service.Factory, session data.Session, args mapof.Any) queue.Result) queue.Result {

	return WithFactory(serverFactory, args, func(factory *service.Factory, args mapof.Any) queue.Result {

		// Execute the handler as a transaction.  factory.WithTransaction attaches the
		// post-commit task spool: tasks that consumers publish (e.g. chained follow-up
		// tasks) are released to the queue only after this transaction commits.
		return withTransactionResult(factory.WithTransaction, func(session data.Session) queue.Result {
			return handler(factory, session, args)
		})
	})
}

// withTransactionResult runs a handler inside a transaction, and returns the handler's own
// queue.Result unless the transaction itself failed
func withTransactionResult(withTransaction func(context.Context, data.TransactionCallbackFunc) (any, error), handler func(data.Session) queue.Result) queue.Result {

	const location = "consumer.withTransactionResult"

	// RULE: the verdict travels in this variable, never through the transaction's return value.
	// Returning the error rolls the transaction back, but a Failure must stay a Failure; see AGENTS.md.
	var result queue.Result
	var handlerRan bool

	_, err := withTransaction(context.Background(), func(session data.Session) (any, error) {
		result = handler(session)
		handlerRan = true
		return nil, result.Error
	})

	// The transaction never reached the handler (e.g. no session), so a retry may succeed
	if !handlerRan {

		if err == nil {
			return queue.Error(derp.Internal(location, "Transaction ended without running the handler"))
		}

		return queue.Error(derp.Wrap(err, location, "Starting transaction"))
	}

	// The handler's own error rolled the transaction back, and its verdict stands
	if result.Error != nil {
		return result
	}

	// The handler succeeded but the commit did not, so nothing it did was kept
	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Committing transaction"))
	}

	return result
}

// WithStream wraps a consumer function, using the "streamId" argument to load a Stream object from the database.
func WithStream(serverFactory ServerFactory, args mapof.Any, handler func(*service.Factory, data.Session, *service.Stream, *model.Stream, mapof.Any) queue.Result) queue.Result {

	const location = "consumer.WithStream"

	return WithSession(serverFactory, args, func(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {

		streamService := factory.Stream()
		stream := model.NewStream()

		if err := streamService.LoadByToken(session, args.GetString("streamId"), &stream); err != nil {
			return queue.Error(derp.Wrap(err, location, "Cannot load stream", args.GetString("streamId")))
		}

		return handler(factory, session, streamService, &stream, args)
	})
}

// WithUser wraps a consumer function, using the "userId" argument to load a User object from the database.
func WithUser(serverFactory ServerFactory, args mapof.Any, handler func(*service.Factory, data.Session, *model.User, mapof.Any) queue.Result) queue.Result {

	const location = "consumer.WithUser"

	return WithSession(serverFactory, args, func(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {

		userService := factory.User()
		user := model.NewUser()

		if err := userService.LoadByToken(session, args.GetString("userId"), &user); err != nil {
			return queue.Error(derp.Wrap(err, location, "Cannot load user", args.GetString("userId")))
		}

		return handler(factory, session, &user, args)
	})
}
