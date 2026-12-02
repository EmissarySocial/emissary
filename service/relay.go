package service

import (
	"iter"
	"net/url"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/delta"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// relayInboxMaxLength matches the longest inbox URL that model.RelaySchema accepts
const relayInboxMaxLength = 1024

// Relay service manages this domain's subscriptions to Mastodon-style relays (RELAYS §1.1)
type Relay struct {
	domainService   *Domain
	queue           func() *queue.Queue
	sendLocator     func(data.Session) SendLocator
	allowPrivateIPs func() bool
}

// NewRelay returns a new instance of the Relay service
func NewRelay() Relay {
	return Relay{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates this service with the latest configuration values
func (service *Relay) Refresh(factory *Factory) {
	service.domainService = factory.Domain()
	service.queue = factory.Queue
	service.sendLocator = factory.SendLocator
	service.allowPrivateIPs = factory.ActivityStream().AllowPrivateIPs
}

/******************************************
 * Common Methods
 ******************************************/

// collection returns the Relay collection for the provided database session
func (service *Relay) collection(session data.Session) data.Collection {
	return session.Collection("Relay")
}

// New returns a new Relay, switched off
func (service *Relay) New() model.Relay {
	return model.NewRelay()
}

// Count returns the number of Relays that match the provided criteria
func (service *Relay) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// Query returns a slice containing every Relay that matches the provided criteria
func (service *Relay) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.Relay, error) {
	result := make([]model.Relay, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// List returns an iterator containing every Relay that matches the provided criteria
func (service *Relay) List(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {
	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// Range returns a Go iterator over every Relay that matches the provided criteria
func (service *Relay) Range(session data.Session, criteria exp.Expression, options ...option.Option) iter.Seq[model.Relay] {

	return func(yield func(model.Relay) bool) {

		relays, err := service.List(session, criteria, options...)

		// Soft fail.  Report, but do not crash.
		if err != nil {
			derp.Report(derp.Wrap(err, "service.Relay.Range", "Creating iterator", criteria))
			return
		}

		defer derp.ReportFunc(relays.Close)

		for relay := model.NewRelay(); relays.Next(&relay); relay = model.NewRelay() {
			if !yield(relay) {
				return
			}
		}
	}
}

// Load retrieves a Relay from the database
func (service *Relay) Load(session data.Session, criteria exp.Expression, relay *model.Relay) error {

	if err := service.collection(session).Load(notDeleted(criteria), relay); err != nil {
		return derp.Wrap(err, "service.Relay.Load", "Loading Relay", criteria)
	}

	return nil
}

// Save adds or updates a Relay in the database, and sends the relay a Follow or an Undo when
// the switch has moved since the record was loaded
func (service *Relay) Save(session data.Session, relay *model.Relay, note string) error {

	const location = "service.Relay.Save"

	// RULE: The inbox must be an https URL, because inbox paths vary between relay software.
	// Validation errors are what a form shows inline, which is where an owner will read this.
	relay.InboxURL = strings.TrimSpace(relay.InboxURL)

	if !isRelayInboxURL(relay.InboxURL) {
		return derp.Validation("A relay's inbox must be an https URL, such as https://relay.example/inbox", location)
	}

	// RULE: Every relay that Save creates is custom.  Only SyncCatalog writes catalog relays, and
	// no form writes the flag, so it never changes after the first save.
	if relay.IsNew() {
		relay.IsCustom = true
	}

	// RULE: Only a custom relay can be renamed.  A catalog relay is always labelled by its host.
	if !relay.IsCustom {
		relay.Label = ""
	}

	// Default the label to the inbox's host
	if strings.TrimSpace(relay.Label) == "" {
		relay.Label = relay.InboxHost()
	}

	// Validate the value before saving
	if _, err := service.Schema().Validate(relay); err != nil {
		return derp.Wrap(err, location, "Validating Relay using RelaySchema", relay.RelayID)
	}

	// RULE: One live record per inbox.  The unique index arbitrates between servers; this
	// check only gives a domain owner a message they can read.
	if err := service.requireUniqueInbox(session, relay); err != nil {
		return derp.Wrap(err, location, "Checking for a duplicate relay", relay.RelayID)
	}

	// Keep any answer the relay sent since this record was loaded
	if err := service.keepStoredAnswer(session, relay); err != nil {
		return derp.Wrap(err, location, "Reading the relay's latest answer", relay.RelayID)
	}

	// Prepare the Follow or Undo that the switch asks for.  It sets the Follow's ID, so it runs before the write.
	send := service.calcTransition(relay) // nolint:scopeguard - must run before the record is saved

	if err := service.collection(session).Save(relay, note); err != nil {
		return derp.Wrap(err, location, "Saving Relay", relay.RelayID)
	}

	// Queued only once the record is written, and delivered only once the transaction commits
	if send != nil {
		send(session)
	}

	return nil
}

// isRelayInboxURL returns TRUE if the value is an https URL with a host, and no user info, query, or fragment
func isRelayInboxURL(value string) bool {

	if len(value) > relayInboxMaxLength {
		return false
	}

	parsed, err := url.Parse(value)

	if err != nil {
		return false
	}

	if parsed.Scheme != "https" {
		return false
	}

	if parsed.Hostname() == "" {
		return false
	}

	if parsed.Opaque != "" {
		return false
	}

	if parsed.User != nil {
		return false
	}

	if parsed.RawQuery != "" {
		return false
	}

	if parsed.ForceQuery {
		return false
	}

	return parsed.Fragment == ""
}

// requireUniqueInbox returns a validation error if another live Relay already uses this Relay's inbox
func (service *Relay) requireUniqueInbox(session data.Session, relay *model.Relay) error {

	const location = "service.Relay.requireUniqueInbox"

	criteria := exp.Equal("inboxUrl", relay.InboxURL).AndNotEqual("_id", relay.RelayID)
	count, err := service.Count(session, criteria)

	if err != nil {
		return derp.Wrap(err, location, "Counting relays with this inbox", relay.InboxURL)
	}

	if count > 0 {
		return derp.Validation("This relay has already been added", location, relay.InboxURL)
	}

	return nil
}

// keepStoredAnswer copies the relay's latest answer into a record whose switch has not moved, so a
// save of a copy loaded before an Accept or Reject arrived does not write the old state back
func (service *Relay) keepStoredAnswer(session data.Session, relay *model.Relay) error {

	const location = "service.Relay.keepStoredAnswer"

	// A new record has no answer yet, and a moved switch replaces whatever answer there was
	if relay.IsNew() {
		return nil
	}

	if relay.StateID.IsChanged() {
		return nil
	}

	stored := model.NewRelay()

	if err := service.LoadByID(session, relay.RelayID, &stored); err != nil {
		return derp.Wrap(err, location, "Loading stored Relay", relay.RelayID)
	}

	// RULE: Only an answer to the Follow this copy knows about, which is the only kind markAnswered writes
	if stored.FollowActivityID != relay.FollowActivityID {
		return nil
	}

	relay.StateID = delta.NewString(stored.StateID.Value())
	relay.StateDate = stored.StateDate
	relay.ActorURL = stored.ActorURL

	return nil
}

// calcTransition updates the Relay for the move its switch has made since it was loaded, and
// returns the delivery that the move needs, or nil if it needs none
func (service *Relay) calcTransition(relay *model.Relay) func(data.Session) {

	if relay.StateID.NotChanged() {
		return nil
	}

	relay.StateDate = time.Now().Unix()

	switch relay.StateID.Value() {

	// Switched on: a new Follow, with a new ID, so an answer to any earlier Follow matches nothing
	case model.RelayStatePending:
		relay.FollowActivityID = service.newFollowActivityID()
		follow := service.followActivity(relay)

		return func(session data.Session) {
			service.send(session, relay.InboxURL, follow)
		}

	// Switched off: undo the Follow that was sent, if any
	case model.RelayStateOff:

		if relay.FollowActivityID == "" {
			return nil
		}

		undo := service.undoActivity(relay)
		relay.FollowActivityID = ""

		return func(session data.Session) {
			service.send(session, relay.InboxURL, undo)
		}
	}

	return nil
}

// Delete switches a custom Relay off, which undoes its Follow, and then removes it (virtual delete)
func (service *Relay) Delete(session data.Session, relay *model.Relay, note string) error {

	const location = "service.Relay.Delete"

	// RULE: A catalog relay can be switched off, but not deleted
	if !relay.IsCustom {
		return derp.BadRequest(location, "A relay from the catalog can be switched off, but not deleted", relay.RelayID)
	}

	// RULE: Unsubscribe before deleting, so the relay drops this domain from its subscribers
	relay.StateID.Set(model.RelayStateOff)
	send := service.calcTransition(relay) // nolint:scopeguard - must run before the record is deleted

	if err := service.collection(session).Delete(relay, note); err != nil {
		return derp.Wrap(err, location, "Deleting Relay", relay.RelayID)
	}

	if send != nil {
		send(session)
	}

	// Gone, but not forgotten (for 30 days, at least).
	return nil
}

/******************************************
 * Answers From the Relay
 ******************************************/

// MarkAccepted records a relay's Accept of the Follow with the provided ID, sent by the relay
// actor at actorURL.  An Accept of any other Follow changes nothing.
func (service *Relay) MarkAccepted(session data.Session, followActivityID string, actorURL string) error {
	return service.markAnswered(session, followActivityID, actorURL, model.RelayStateAccepted)
}

// MarkRejected records a relay's Reject of the Follow with the provided ID, sent by the relay
// actor at actorURL.  A Reject of any other Follow changes nothing.
func (service *Relay) MarkRejected(session data.Session, followActivityID string, actorURL string) error {
	return service.markAnswered(session, followActivityID, actorURL, model.RelayStateRejected)
}

// markAnswered writes a relay's answer to the Follow with the provided ID
func (service *Relay) markAnswered(session data.Session, followActivityID string, actorURL string, stateID string) error {

	const location = "service.Relay.markAnswered"

	// RULE: An empty ID would match every relay that is switched off
	if followActivityID == "" {
		return derp.BadRequest(location, "Follow ID is required")
	}

	// Find the Relay that sent this Follow.  None means the answer is to an old Follow.
	relay := model.NewRelay()

	if err := service.Load(session, exp.Equal("followActivityId", followActivityID), &relay); err != nil {

		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Loading Relay", followActivityID)
	}

	// RULE: Only the relay's own host may answer for it
	if !isSameHostname(actorURL, relay.InboxURL) {
		return derp.Forbidden(location, "Answer must come from the relay's own host", actorURL, relay.InboxURL)
	}

	// RULE: One $set matched on the Follow's ID, never Save, so an answer that arrives after the
	// switch moved matches nothing, and an edit made at the same moment on another server survives
	criteria := exp.Equal("_id", relay.RelayID).
		AndEqual("followActivityId", followActivityID).
		AndEqual("deleteDate", 0)

	update := bson.M{
		"$set": bson.M{
			"stateId":    stateID,
			"actorUrl":   actorURL,
			"stateDate":  time.Now().Unix(),
			"updateDate": time.Now().UnixMilli(),
			"note":       "Relay answered " + stateID,
		},
		"$inc": bson.M{"signature": 1},
	}

	if err := queries.RawUpdate(session.Context(), service.collection(session), criteria, update); err != nil {
		return derp.Wrap(err, location, "Recording relay answer", relay.RelayID)
	}

	return nil
}

/******************************************
 * Generic Data Methods
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *Relay) ObjectType() string {
	return "Relay"
}

// ObjectNew returns a fully initialized model.Relay as a data.Object.
func (service *Relay) ObjectNew() data.Object {
	result := model.NewRelay()
	return &result
}

// ObjectID returns the unique ID of the provided Relay. Implements the ModelService interface.
func (service *Relay) ObjectID(object data.Object) primitive.ObjectID {

	if relay, ok := object.(*model.Relay); ok {
		return relay.RelayID
	}

	return primitive.NilObjectID
}

// ObjectQuery returns every Relay that matches the provided criteria. Implements the ModelService interface.
func (service *Relay) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return service.collection(session).Query(result, notDeleted(criteria), options...)
}

// ObjectLoad retrieves a single Relay as a data.Object. Implements the ModelService interface.
func (service *Relay) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewRelay()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave adds or updates a Relay in the database. Implements the ModelService interface.
func (service *Relay) ObjectSave(session data.Session, object data.Object, note string) error {

	if relay, ok := object.(*model.Relay); ok {
		return service.Save(session, relay, note)
	}

	return derp.Internal("service.Relay.ObjectSave", "Invalid object type", object)
}

// ObjectDelete marks a Relay as deleted. Implements the ModelService interface.
func (service *Relay) ObjectDelete(session data.Session, object data.Object, note string) error {

	if relay, ok := object.(*model.Relay); ok {
		return service.Delete(session, relay, note)
	}

	return derp.Internal("service.Relay.ObjectDelete", "Invalid object type", object)
}

// ObjectUserCan reports whether the provided Authorization may run an action on a Relay. Implements the ModelService interface.
func (service *Relay) ObjectUserCan(_ data.Object, _ model.Authorization, _ string) error {
	return derp.Unauthorized("service.Relay.ObjectUserCan", "Not Authorized")
}

// Schema returns the rosetta schema that describes a Relay
func (service *Relay) Schema() schema.Schema {
	return schema.New(model.RelaySchema())
}

/******************************************
 * Common Queries
 ******************************************/

// LoadByID retrieves a single Relay using its unique ID
func (service *Relay) LoadByID(session data.Session, relayID primitive.ObjectID, result *model.Relay) error {
	return service.Load(session, exp.Equal("_id", relayID), result)
}

// QueryAll returns every Relay on this domain, sorted by label
func (service *Relay) QueryAll(session data.Session) ([]model.Relay, error) {
	return service.Query(session, exp.All(), option.SortAsc("label"))
}

// RangeAccepted returns an iterator over every Relay that accepted this domain's Follow
func (service *Relay) RangeAccepted(session data.Session) iter.Seq[model.Relay] {
	return service.Range(session, exp.Equal("stateId", model.RelayStateAccepted))
}

// IsAccepted returns TRUE if the actor is a relay that accepted this domain's Follow, which is
// what "a relay this domain follows" means
func (service *Relay) IsAccepted(session data.Session, actorURL string) (bool, error) {

	const location = "service.Relay.IsAccepted"

	// RULE: An empty URL would match every relay that has not answered yet
	if actorURL == "" {
		return false, nil
	}

	count, err := service.Count(session, exp.Equal("actorUrl", actorURL).AndEqual("stateId", model.RelayStateAccepted))

	if err != nil {
		return false, derp.Wrap(err, location, "Counting accepted Relays", actorURL)
	}

	return count > 0, nil
}

// RangeActive returns an iterator over every Relay that is switched on, answered or not
func (service *Relay) RangeActive(session data.Session) iter.Seq[model.Relay] {
	return service.Range(session, exp.NotEqual("stateId", model.RelayStateOff))
}
