package consumer

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/sender"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
)

// MoveUser is a background task that finalizes moving a user to a new server.
// It issues a `Move` message to the target server and to all followers, then deletes or updates
// all related records in the local database.
func MoveUser(factory *service.Factory, session data.Session, user *model.User, args mapof.Any) queue.Result {

	const location = "consumer.MoveUser"

	/******************************************
	 * 1: Collect Prerequisite Data
	 ******************************************/

	// Collect target Actor
	newActorURL := args.GetString("actor")

	// RULE: new actor url is required
	if newActorURL == "" {
		return queue.Failure(derp.BadRequest(location, "Actor URL is required"))
	}

	// RULE: new actor url must be a valid URL
	if uri.NotValidURL(newActorURL) {
		return queue.Failure(derp.BadRequest(location, "Actor URL is not a valid URL", newActorURL))
	}

	// Collect Oracle value to forward new requests to later.
	movedTo := args.GetString("oracle")

	/******************************************
	 * 2: Send a `Move` to the Target Actor
	 ******************************************/

	// Send a `Move` message to the target server (published post-commit). The activity carries its
	// own recipient in `to`; hannibal/sender resolves the inbox, and the signing key is resolved via
	// SendLocator.Actor(user URL). Tenant routing uses the activity's `actor` host. See F5.
	postcommit.Publish(session, factory.Queue(), sender.OutboxSendToAllRecipients, mapof.Any{
		vocab.AtContext:      vocab.ContextTypeActivityStreams,
		vocab.PropertyTo:     []string{newActorURL},
		vocab.PropertyActor:  user.ActivityPubURL(),
		vocab.PropertyType:   vocab.ActivityTypeMove,
		vocab.PropertyObject: user.ActivityPubURL(),
		vocab.PropertyTarget: newActorURL,
	})

	/******************************************
	 * 3. Send a `Move` to all Followers
	 ******************************************/

	// Send `Move` message to all followers
	followers := factory.Follower().RangeByUserID(session, user.UserID)

	// NOTE: this previously called queue.NewTask (the turbine CONSTRUCTOR) and discarded
	// the result, so follower `Move` messages were never actually published.  Fixed as
	// part of the post-commit conversion.
	for follower := range followers {
		postcommit.Publish(session, factory.Queue(), sender.OutboxSendToAllRecipients, mapof.Any{
			vocab.AtContext:      vocab.ContextTypeActivityStreams,
			vocab.PropertyTo:     []string{follower.Actor.ProfileURL},
			vocab.PropertyActor:  user.ActivityPubURL(),
			vocab.PropertyType:   vocab.ActivityTypeMove,
			vocab.PropertyObject: user.ActivityPubURL(),
			vocab.PropertyTarget: newActorURL,
		})
	}

	/******************************************
	 * 3. Update/Delete Records in Profile
	 ******************************************/

	// Mark related Streams as `MovedTo`
	if err := factory.Stream().MoveByUserID(session, user.UserID, movedTo); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Streams"))
	}

	// Delete related Annotations
	if err := factory.Annotation().DeleteByUserID(session, user.UserID, "moved"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Annotations"))
	}

	// Delete related Outbox Messages
	if err := factory.Outbox().DeleteByParentID(session, model.ActorTypeUser, user.UserID); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Outbox messages"))
	}

	// Delete related Outbox2 activities
	if err := factory.Outbox2().DeleteByActor(session, model.ActorTypeUser, user.UserID); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Outbox2 activities"))
	}

	// Delete related NewsFeed/NewsItem
	if err := factory.NewsFeed().DeleteByUserID(session, user.UserID, "moved"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related NewsFeed/NewsItems"))
	}

	// Delete related Collections
	if err := factory.Collection().DeleteByUserID(session, user.UserID, "moved"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Collections"))
	}

	// Delete related Folders
	if err := factory.Folder().DeleteByUserID(session, user.UserID, "moved"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Folders"))
	}

	// Delete related Rules
	if err := factory.Rule().DeleteByUserID(session, user.UserID, "moved"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Rules"))
	}

	// Delete related Following
	if err := factory.Following().DeleteByUserID(session, user.UserID, "moved"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Following records"))
	}

	// Delete related Followers
	if err := factory.Follower().DeleteByUserID(session, user.UserID, "moved"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Followers"))
	}

	// Delete related Privileges
	if err := factory.Privilege().DeleteByUserID(session, user.UserID, "moved"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Privileges"))
	}

	// Delete related Products
	if err := factory.Product().DeleteByUserID(session, user.UserID, "moved"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Products"))
	}

	// Delete related Merchant Accounts
	if err := factory.MerchantAccount().DeleteByUserID(session, user.UserID, "moved"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related MerchantAccounts"))
	}

	// Delete related Circles
	if err := factory.Circle().DeleteByUserID(session, user.UserID, "moved"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Circles"))
	}

	// Delete related Notifications (owned by this User as recipient)
	if err := factory.Notification().DeleteByUserID(session, user.UserID, "moved"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Notifications"))
	}

	// Delete related Responses
	if err := factory.Response().DeleteByUserID(session, user.UserID, "moved"); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting related Responses"))
	}

	// Woot.
	return queue.Success()
}
