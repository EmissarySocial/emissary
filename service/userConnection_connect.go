package service

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/uri"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Remote Connection
 *
 * A settings save writes the record and queues this task, which talks to the
 * remote service after the commit and records the outcome through the same
 * writer and state rules as every other save (BUG-006079).
 ******************************************/

// TaskUserConnectionConnect is the queue task that installs a connection at its remote service,
// or removes it, and records the outcome
const TaskUserConnectionConnect = "UserConnection-Connect"

// userConnectionMessageRefusedSetup tells the User that the remote service refused a request
// for a reason it did not explain in a way Emissary can repeat
const userConnectionMessageRefusedSetup = "The service would not finish setting up this connection. Check your settings, then save them to try again."

// publishConnect queues the task that installs this connection at its remote service, or removes it
func (service *UserConnection) publishConnect(session data.Session, userConnection *model.UserConnection) {

	postcommit.Publish(
		session,
		service.queue,
		TaskUserConnectionConnect,
		mapof.Any{
			"hostname":         uri.Hostname(service.host),
			"userConnectionId": userConnection.UserConnectionID.Hex(),
		},
	)
}

// Connect installs a connection at its remote service, or removes it, and records the outcome.
// It returns an error only when a retry could still succeed.
func (service *UserConnection) Connect(session data.Session, userConnectionID primitive.ObjectID) error {

	const location = "service.UserConnection.Connect"

	userConnection := model.NewUserConnection()

	if err := service.Load(session, exp.Equal("_id", userConnectionID), &userConnection); err != nil {

		// A connection deleted since its save has nothing left to install
		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Loading UserConnection", userConnectionID)
	}

	if err := service.connect(session, &userConnection); err != nil {

		if err := service.recordConnectError(&userConnection, err); err != nil {
			return derp.Wrap(err, location, "Unable to connect to "+userConnection.Label(), userConnectionID)
		}
	}

	if err := service.save(session, &userConnection, "Connected to "+userConnection.Label()); err != nil {
		return derp.Wrap(err, location, "Saving the outcome", userConnectionID)
	}

	return nil
}

// recordConnectError sets the state that a failed connection attempt leaves behind, and returns
// the error back only when a retry could still succeed
func (service *UserConnection) recordConnectError(userConnection *model.UserConnection, err error) error {

	// A rate limit or an outage passes, so the task waits and tries again
	if isTooMany, _ := derp.IsTooManyRequests(err); isTooMany {
		return err
	}

	if !derp.IsClientError(err) {
		return err
	}

	// RULE: these four carry a sentence written for the User at the ROOT of the chain
	// (tools/mailchimp describeError and the Validate functions), so the root is what is shown.
	switch {

	case derp.IsUnauthorized(err), derp.IsForbidden(err):
		userConnection.StateID.Set(model.UserConnectionStateReconnect)
		userConnection.StateMessage = derp.RootMessage(err)
		return nil

	case derp.IsNotFound(err):

		// RULE: an audience that does not exist was never set up, so the User may paste another.
		// The settings page offers the Audience ID again only while none is stored (D43).
		userConnection.Data.Remove(model.UserConnectionDataAudienceID)
		userConnection.Data.Remove(model.UserConnectionDataAudienceName)
		userConnection.StateID.Set(model.UserConnectionStatePending)
		userConnection.StateMessage = derp.RootMessage(err)
		return nil

	case derp.IsValidation(err):
		userConnection.StateID.Set(model.UserConnectionStatePending)
		userConnection.StateMessage = derp.RootMessage(err)
		return nil
	}

	// Any other refusal carries the remote service's own words, which may quote a request, so
	// the User reads a fixed sentence and the error goes to the log.
	derp.Report(err)
	userConnection.StateID.Set(model.UserConnectionStatePending)
	userConnection.StateMessage = userConnectionMessageRefusedSetup

	return nil
}
