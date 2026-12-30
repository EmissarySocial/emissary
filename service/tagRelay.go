package service

import (
	"errors"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/collections"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

/******************************************
 * Tag Relays
 *
 * The @application actor follows one relay actor per
 * #hashtag that someone here follows, at each relay the
 * admin switched on (tags.pub, FediBuzz, or both), so tagged
 * posts from across the fediverse arrive once for the whole
 * server.  Announces from a relay feed the same delivery.
 ******************************************/

// TaskSubscribeTagRelay is the queue task that makes @application follow a tag's relay
const TaskSubscribeTagRelay = "SubscribeTagRelay"

// TaskUnsubscribeTagRelay is the queue task that stops following a tag's relay once nobody here follows the tag
const TaskUnsubscribeTagRelay = "UnsubscribeTagRelay"

// TaskSyncTagRelays is the queue task that brings every subscription in line with the relays the admin switched on
const TaskSyncTagRelays = "SyncTagRelays"

// tagRelayBuzzHost is the host of the FediBuzz relay
const tagRelayBuzzHost = "relay.fedi.buzz"

// TaskBackfillTagFollow is the queue task that copies a tag's recent relay posts into one User's timeline
const TaskBackfillTagFollow = "BackfillTagFollow"

// tagRelayBackfillMax is the most recent posts copied into a timeline when a User follows a tag
const tagRelayBackfillMax = 20

// TagRelay manages the @application actor's subscriptions to #hashtag relays
type TagRelay struct {
	activityService  *ActivityStream
	domainService    *Domain
	followingService *Following
	outboxService    *Outbox2
	tagFollowService *TagFollow
}

// NewTagRelay returns a fully initialized TagRelay service
func NewTagRelay() TagRelay {
	return TagRelay{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service
func (service *TagRelay) Refresh(factory *Factory) {
	service.activityService = factory.ActivityStream()
	service.domainService = factory.Domain()
	service.followingService = factory.Following()
	service.outboxService = factory.Outbox2()
	service.tagFollowService = factory.TagFollow()
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the TagRelay collection for the provided database session
func (service *TagRelay) collection(session data.Session) data.Collection {
	return session.Collection("TagRelay")
}

// Load retrieves the one TagRelay that matches the criteria
func (service *TagRelay) Load(session data.Session, criteria exp.Expression, tagRelay *model.TagRelay) error {

	if err := service.collection(session).Load(notDeleted(criteria), tagRelay); err != nil {
		return derp.Wrap(err, "service.TagRelay.Load", "Loading TagRelay", criteria)
	}

	return nil
}

// Save adds or updates a TagRelay in the database
func (service *TagRelay) Save(session data.Session, tagRelay *model.TagRelay, note string) error {

	if err := service.collection(session).Save(tagRelay, note); err != nil {
		return derp.Wrap(err, "service.TagRelay.Save", "Saving TagRelay", tagRelay.Value)
	}

	return nil
}

// Query returns every TagRelay that matches the criteria
func (service *TagRelay) Query(session data.Session, criteria exp.Expression) ([]model.TagRelay, error) {

	result := make([]model.TagRelay, 0)

	if err := service.collection(session).Query(&result, notDeleted(criteria)); err != nil {
		return nil, derp.Wrap(err, "service.TagRelay.Query", "Querying TagRelays", criteria)
	}

	return result, nil
}

// LoadByValue retrieves the TagRelay for a normalized tag value at one relay provider
func (service *TagRelay) LoadByValue(session data.Session, value string, providerID string, tagRelay *model.TagRelay) error {

	criteria := exp.Equal("value", value).AndEqual("provider", providerID)

	// Records made before there was a choice of relay have no provider, and were tags.pub's.
	// MongoDB matches a missing field with nil, not with ""
	if providerID == model.TagRelayProviderTagsPub {
		criteria = exp.Equal("value", value).And(exp.In("provider", []any{nil, "", model.TagRelayProviderTagsPub}))
	}

	return service.Load(session, criteria, tagRelay)
}

// LoadByActorURL retrieves the TagRelay whose relay actor has this URL
func (service *TagRelay) LoadByActorURL(session data.Session, actorURL string, tagRelay *model.TagRelay) error {
	return service.Load(session, exp.Equal("actorUrl", actorURL), tagRelay)
}

// LoadByFollowID retrieves the TagRelay whose Follow activity has this ID
func (service *TagRelay) LoadByFollowID(session data.Session, followID string, tagRelay *model.TagRelay) error {
	return service.Load(session, exp.Equal("followId", followID), tagRelay)
}

/******************************************
 * Custom Methods
 ******************************************/

// Subscribe makes the @application actor follow a tag's relay at every relay provider the admin
// switched on, unless it already does or nobody here follows the tag any more
func (service *TagRelay) Subscribe(session data.Session, value string, name string) error {

	const location = "service.TagRelay.Subscribe"

	// RULE: Only subscribe while someone still follows the tag
	if followed, err := service.tagFollowService.IsFollowedByAnyone(session, value); err != nil {
		return derp.Wrap(err, location, "Counting TagFollows", value)
	} else if !followed {
		return nil
	}

	// Subscribe at each relay that is switched on.  One that fails does not stop the others,
	// and the task runs again for it, finding the others already done.
	errs := make([]error, 0)

	for _, providerID := range service.Providers() {
		if err := service.subscribeAt(session, providerID, value, name); err != nil {
			errs = append(errs, derp.Wrap(err, location, "Subscribing", providerID, value))
		}
	}

	// Subscribe and save
	return errors.Join(errs...)
}

// subscribeAt makes the @application actor follow a tag's relay at one relay provider
func (service *TagRelay) subscribeAt(session data.Session, providerID string, value string, name string) error {

	const location = "service.TagRelay.subscribeAt"

	// RULE: One subscription per tag at each relay
	existing := model.NewTagRelay()
	if err := service.LoadByValue(session, value, providerID, &existing); err == nil {
		return nil
	} else if !derp.IsNotFound(err) {
		return derp.Wrap(err, location, "Loading TagRelay", value)
	}

	// Find the relay's actor for this tag
	relayName := TagRelayName(name)
	actor, err := service.relayActor(providerID, relayName)

	if err != nil {
		return derp.Wrap(err, location, "Loading relay actor", providerID, relayName)
	}

	// Record the subscription before sending, so the relay's Accept can find it
	tagRelay := model.NewTagRelay()
	tagRelay.Provider = providerID
	tagRelay.Name = relayName
	tagRelay.Value = value
	tagRelay.ActorURL = actor.ID()
	tagRelay.FollowID = service.domainService.ActorID() + "#follows/" + tagRelay.TagRelayID.Hex()

	if err := service.Save(session, &tagRelay, "Subscribed"); err != nil {
		return derp.Wrap(err, location, "Saving TagRelay", value)
	}

	// Send the Follow through the delivery pipeline, after this transaction commits
	if err := service.outboxService.SendFollow(session, service.domainService.ActorID(), tagRelay.FollowID, tagRelay.ActorURL); err != nil {
		return derp.Wrap(err, location, "Sending Follow", tagRelay.ActorURL)
	}

	// Following, at last
	return nil
}

// Unsubscribe stops following a tag's relays, at every relay provider, once nobody here follows the tag
func (service *TagRelay) Unsubscribe(session data.Session, value string) error {

	const location = "service.TagRelay.Unsubscribe"

	// RULE: Keep the subscriptions while anyone still follows the tag
	if followed, err := service.tagFollowService.IsFollowedByAnyone(session, value); err != nil {
		return derp.Wrap(err, location, "Counting TagFollows", value)
	} else if followed {
		return nil
	}

	// Find every subscription to this tag; none means there's nothing to undo
	tagRelays, err := service.Query(session, exp.Equal("value", value))

	if err != nil {
		return derp.Wrap(err, location, "Loading TagRelays", value)
	}

	// Undo each one
	for index := range tagRelays {
		if err := service.undo(session, &tagRelays[index]); err != nil {
			return derp.Wrap(err, location, "Undoing TagRelay", value)
		}
	}

	// Unsubscribed, unbothered
	return nil
}

// Sync follows every followed tag at the relay providers the admin switched on,
// and unfollows it at the ones switched off
func (service *TagRelay) Sync(session data.Session) error {

	const location = "service.TagRelay.Sync"

	// Load every subscription
	tagRelays, err := service.Query(session, exp.All())

	if err != nil {
		return derp.Wrap(err, location, "Loading TagRelays")
	}

	// Undo the ones at relays that are now switched off
	providers := service.Providers()

	for index := range tagRelays {

		if slices.Contains(providers, tagRelays[index].ProviderID()) {
			continue
		}

		if err := service.undo(session, &tagRelays[index]); err != nil {
			return derp.Wrap(err, location, "Undoing TagRelay", tagRelays[index].Value)
		}
	}

	// Subscribe every followed tag at the relays that are switched on
	if len(providers) > 0 {
		if err := service.tagFollowService.QueueSubscribeAll(session); err != nil {
			return derp.Wrap(err, location, "Queueing subscriptions")
		}
	}

	// In sync, like a boy band
	return nil
}

// QueueSync asks the queue to run Sync once this transaction commits
func (service *TagRelay) QueueSync(session data.Session) {
	service.tagFollowService.queueRelayTask(session, TaskSyncTagRelays, mapof.Any{}, "all")
}

// undo tells a relay to stop sending a tag, quoting the original Follow, and forgets the subscription
func (service *TagRelay) undo(session data.Session, tagRelay *model.TagRelay) error {

	const location = "service.TagRelay.undo"

	// Tell the relay to stop, quoting the original Follow so it knows which one to reverse
	follow := mapof.Any{
		vocab.PropertyID:     tagRelay.FollowID,
		vocab.PropertyType:   vocab.ActivityTypeFollow,
		vocab.PropertyActor:  service.domainService.ActorID(),
		vocab.PropertyObject: tagRelay.ActorURL,
	}

	if err := service.outboxService.SendUndoFollow(session, service.domainService.ActorID(), follow); err != nil {
		return derp.Wrap(err, location, "Sending Undo", tagRelay.ActorURL)
	}

	// Forget the subscription
	if err := service.collection(session).HardDelete(exp.Equal("_id", tagRelay.TagRelayID)); err != nil {
		return derp.Wrap(err, location, "Deleting TagRelay", tagRelay.Value)
	}

	// Gone, but not forgotten.  Well, forgotten.
	return nil
}

// Providers returns the relay providers that the admin switched on, in a fixed order
func (service *TagRelay) Providers() []string {

	domain := service.domainService.Cached()
	result := make([]string, 0, 2)

	if domain.TagRelayTagsPub {
		result = append(result, model.TagRelayProviderTagsPub)
	}

	if domain.TagRelayBuzz {
		result = append(result, model.TagRelayProviderBuzz)
	}

	return result
}

// relayActor loads the actor that a relay provider uses for one tag
func (service *TagRelay) relayActor(providerID string, relayName string) (streams.Document, error) {

	const location = "service.TagRelay.relayActor"

	// Name the relay's actor for this tag.  The client stack turns "#name" into
	// name@tags.pub, and FediBuzz names its actors by URL
	address := "#" + relayName

	if providerID == model.TagRelayProviderBuzz {
		address = TagRelayBuzzURL(relayName)
	}

	// Load the actor
	actor, err := service.activityService.AppClient().Load(address)

	if err != nil {
		return streams.NilDocument(), derp.Wrap(err, location, "Loading relay actor", address)
	}

	// RULE: The relay must answer with an Actor
	if !actor.IsActor() {
		return streams.NilDocument(), derp.NotFound(location, "Relay did not return an Actor", address)
	}

	// Found 'em
	return actor, nil
}

// Accept marks a subscription active when its relay accepts the Follow
func (service *TagRelay) Accept(session data.Session, followID string, actorURL string) error {

	const location = "service.TagRelay.Accept"

	tagRelay := model.NewTagRelay()
	if err := service.LoadByFollowID(session, followID, &tagRelay); err != nil {
		return derp.Wrap(err, location, "Loading TagRelay", followID)
	}

	// RULE: Only the relay that was followed may accept
	if tagRelay.ActorURL != actorURL {
		return derp.Forbidden(location, "Accept is not from the followed relay", tagRelay.ActorURL, actorURL)
	}

	tagRelay.State = model.TagRelayStateActive

	if err := service.Save(session, &tagRelay, "Accepted"); err != nil {
		return derp.Wrap(err, location, "Saving TagRelay", followID)
	}

	// Accepted. Like a cool kid.
	return nil
}

// Reject removes a subscription when its relay rejects the Follow
func (service *TagRelay) Reject(session data.Session, followID string, actorURL string) error {

	const location = "service.TagRelay.Reject"

	tagRelay := model.NewTagRelay()
	if err := service.LoadByFollowID(session, followID, &tagRelay); err != nil {
		return derp.Wrap(err, location, "Loading TagRelay", followID)
	}

	// RULE: Only the relay that was followed may reject
	if tagRelay.ActorURL != actorURL {
		return derp.Forbidden(location, "Reject is not from the followed relay", tagRelay.ActorURL, actorURL)
	}

	if err := service.collection(session).HardDelete(exp.Equal("_id", tagRelay.TagRelayID)); err != nil {
		return derp.Wrap(err, location, "Deleting TagRelay", followID)
	}

	// Rejection builds character
	return nil
}

// Backfill copies a tag's most recent relay posts into one User's home timeline
func (service *TagRelay) Backfill(session data.Session, userID primitive.ObjectID, name string) error {

	const location = "service.TagRelay.Backfill"

	// Copy from each relay that is switched on.  A post that two relays both carry is saved once.
	relayName := TagRelayName(name)
	value := model.ToToken(name)

	for _, providerID := range service.Providers() {

		// Load the relay's actor and its outbox
		actor, err := service.relayActor(providerID, relayName)

		if err != nil {
			derp.Report(derp.Wrap(err, location, "Loading relay actor", providerID, relayName))
			continue
		}

		outbox, err := actor.Outbox().Load()

		if err != nil {
			derp.Report(derp.Wrap(err, location, "Loading relay outbox", providerID, relayName))
			continue
		}

		// Copy each recent public post that really carries the tag
		for item := range collections.RangeDocuments(outbox, collections.WithMaxDocuments(tagRelayBackfillMax)) {

			post, err := relayPost(item)

			if err != nil {
				derp.Report(derp.Wrap(err, location, "Loading relayed post", item.ID()))
				continue
			}

			if !IsPublicPost(post) || !slices.Contains(DocumentTagValues(post), value) {
				continue
			}

			if err := service.followingService.SaveTaggedNewsItem(session, userID, name, post); err != nil {
				derp.Report(derp.Wrap(err, location, "Saving news item", userID, post.ID()))
			}
		}
	}

	// Back to the future
	return nil
}

/******************************************
 * Helpers
 ******************************************/

// TagRelayName returns the name a relay knows a tag by: lowercase, without the leading #
func TagRelayName(name string) string {
	return strings.ToLower(TagFollowName(name))
}

// TagRelayBuzzURL returns the FediBuzz actor for a tag, named the way FediBuzz names it
func TagRelayBuzzURL(relayName string) string {

	// FediBuzz files posts under a tag without accents, spaces or dashes, but takes a
	// Follow's URL as-is, so following "café" would never match a post tagged #café
	stripAccents := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

	if plain, _, err := transform.String(stripAccents, relayName); err == nil {
		relayName = plain
	}

	relayName = strings.NewReplacer(" ", "", "-", "").Replace(relayName)
	return "https://" + tagRelayBuzzHost + "/tag/" + url.PathEscape(relayName)
}

// relayPost returns the post a relay item points to: the object of an Announce, or the item itself
func relayPost(item streams.Document) (streams.Document, error) {

	if item.Type() == vocab.ActivityTypeAnnounce {
		return item.Object().Load()
	}

	return item.Load()
}
