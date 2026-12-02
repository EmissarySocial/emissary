package service

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/hannibal/datetime"
	"github.com/benpate/hannibal/sender"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TaskReceiveSharedInbox is the queue task that holds one activity a relay delivered to the
// Application actor's inbox, for the consumer to read later
const TaskReceiveSharedInbox = "ReceiveActivityPub-SharedInbox"

/******************************************
 * Relay Activities
 *
 * A relay subscription is a Follow of the Public collection, sent from
 * the domain's Application actor to the relay's inbox, as Mastodon sends
 * it. Switching the relay off sends an Undo that embeds the Follow.
 ******************************************/

// newFollowActivityID mints the ID of a new Follow, under the Application actor
func (service *Relay) newFollowActivityID() string {
	return service.domainService.ActorID() + "/follow/" + primitive.NewObjectID().Hex()
}

// followActivity returns the Follow of the Public collection that subscribes this domain to the relay
func (service *Relay) followActivity(relay *model.Relay) mapof.Any {

	// RULE: No `to`, as in Mastodon's relay Follow.  The relay is reached through its inbox.
	return mapof.Any{
		vocab.AtContext:      vocab.ContextTypeActivityStreams,
		vocab.PropertyID:     relay.FollowActivityID,
		vocab.PropertyType:   vocab.ActivityTypeFollow,
		vocab.PropertyActor:  service.domainService.ActorID(),
		vocab.PropertyObject: vocab.NamespaceActivityStreamsPublic,
	}
}

// undoActivity returns the Undo of the Follow that the relay was sent most recently
func (service *Relay) undoActivity(relay *model.Relay) mapof.Any {

	// The Undo embeds the whole Follow, so the relay can match it by ID or by content
	return mapof.Any{
		vocab.AtContext:         vocab.ContextTypeActivityStreams,
		vocab.PropertyID:        service.domainService.ActorID() + "/undo/" + primitive.NewObjectID().Hex(),
		vocab.PropertyType:      vocab.ActivityTypeUndo,
		vocab.PropertyActor:     service.domainService.ActorID(),
		vocab.PropertyObject:    service.followActivity(relay),
		vocab.PropertyPublished: datetime.Now(),
	}
}

// send queues one signed delivery of the activity to the relay's inbox, published after commit
func (service *Relay) send(session data.Session, inboxURL string, activity mapof.Any) {

	const location = "service.Relay.send"

	args, err := relayDeliveryArgs(inboxURL, activity)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Preparing relay delivery", inboxURL))
		return
	}

	postcommit.Publish(session, service.queue(), sender.OutboxSendToSingleRecipient, args)
}

// relayDeliveryArgs returns the arguments of an Outbox:SendToSingleRecipient task that delivers
// the activity to the inbox, signed by the activity's own actor
func relayDeliveryArgs(inboxURL string, activity mapof.Any) (mapof.Any, error) {

	const location = "service.relayDeliveryArgs"

	body, err := json.Marshal(activity)

	if err != nil {
		return nil, derp.Wrap(err, location, "Serializing activity", activity.GetString(vocab.PropertyID))
	}

	result := mapof.Any{
		"actor": activity.GetString(vocab.PropertyActor),
		"inbox": inboxURL,
		"body":  string(body),
	}

	return result, nil
}

// UnsubscribeAll sends an Undo to every relay that is switched on, right away rather than through
// the queue.  A failure is reported, and the rest are still sent.
func (service *Relay) UnsubscribeAll(session data.Session) {

	// RULE: Not through the queue.  This runs just before the domain is deleted, after which no
	// queued task could find the domain's key.
	locator := service.sendLocator(session).BoundToSender(service.domainService.ActorID())
	deliverer := sender.New(locator, service.queue(), sender.AllowPrivateIPs(service.allowPrivateIPs()))

	service.unsubscribeAll(session, deliverer.SendToSingleRecipient)
}

// unsubscribeAll sends an Undo to every relay that is switched on, through the provided delivery
func (service *Relay) unsubscribeAll(session data.Session, deliver func(mapof.Any) queue.Result) {

	const location = "service.Relay.unsubscribeAll"

	for relay := range service.RangeActive(session) {

		// A relay that has no Follow on record has nothing to undo
		if relay.FollowActivityID == "" {
			continue
		}

		args, err := relayDeliveryArgs(relay.InboxURL, service.undoActivity(&relay))

		if err != nil {
			derp.Report(derp.Wrap(err, location, "Preparing Undo", relay.RelayID))
			continue
		}

		result := deliver(args)

		if result.Status == queue.ResultStatusSuccess {
			continue
		}

		// A requeue carries no error, but there is no queue left to retry it
		err = result.Error

		if err == nil {
			err = derp.Internal(location, "Relay did not take the Undo", result.Status)
		}

		derp.Report(derp.Wrap(err, location, "Sending Undo to relay", relay.RelayID, relay.InboxURL))
	}
}

// isSameHostname returns TRUE if both URLs parse and name the same host
func isSameHostname(first string, second string) bool {

	firstURL, err := url.Parse(first)

	if err != nil {
		return false
	}

	secondURL, err := url.Parse(second)

	if err != nil {
		return false
	}

	if firstURL.Hostname() == "" {
		return false
	}

	return strings.EqualFold(firstURL.Hostname(), secondURL.Hostname())
}
