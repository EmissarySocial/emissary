package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/sender"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/delta"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests store each Relay as BSON and decode it on every read, because a delta.String
// learns its original value only from a decode.  data-mock hands back copies of the saved
// struct instead, which would carry the switch's last move into the next request.

/******************************************
 * In-Memory Fakes
 ******************************************/

// relayCollection is an in-memory data.Collection that stores model.Relay records as BSON
type relayCollection struct {
	records [][]byte
}

// Context implements the data.Collection interface, returning a background context
func (c *relayCollection) Context() context.Context { return context.Background() }

// decodeAll returns every stored Relay, decoded as a database would decode it
func (c *relayCollection) decodeAll() []model.Relay {

	result := make([]model.Relay, 0, len(c.records))

	for _, record := range c.records {
		relay := model.NewRelay()

		if err := bson.Unmarshal(record, &relay); err != nil {
			panic(err) // The fake only stores what it marshalled itself
		}

		result = append(result, relay)
	}

	return result
}

// matching returns every stored Relay that satisfies the criteria
func (c *relayCollection) matching(criteria exp.Expression) []model.Relay {

	result := make([]model.Relay, 0)

	for _, relay := range c.decodeAll() {
		if matchesRelay(criteria, relay) {
			result = append(result, relay)
		}
	}

	return result
}

// Count implements the data.Collection interface
func (c *relayCollection) Count(criteria exp.Expression, _ ...option.Option) (int64, error) {
	return int64(len(c.matching(criteria))), nil
}

// Query fills a *[]model.Relay with every matching Relay, sorted by label
func (c *relayCollection) Query(target any, criteria exp.Expression, _ ...option.Option) error {

	result, ok := target.(*[]model.Relay)

	if !ok {
		return derp.Internal("test", "unexpected target type")
	}

	*result = c.matching(criteria)

	sort.SliceStable(*result, func(a int, b int) bool {
		return (*result)[a].Label < (*result)[b].Label
	})

	return nil
}

// Iterator returns every matching Relay, in insertion order
func (c *relayCollection) Iterator(criteria exp.Expression, _ ...option.Option) (data.Iterator, error) {
	return &relayIterator{records: c.matching(criteria)}, nil
}

// Load decodes the first matching Relay into the target
func (c *relayCollection) Load(criteria exp.Expression, target data.Object, _ ...option.Option) error {

	matches := c.matching(criteria)

	if len(matches) == 0 {
		return derp.NotFound("test", "not found")
	}

	relay, ok := target.(*model.Relay)

	if !ok {
		return derp.Internal("test", "unexpected target type")
	}

	*relay = matches[0]
	return nil
}

// Save stamps the journal the way data-mongo does, and stores the Relay as BSON
func (c *relayCollection) Save(object data.Object, note string) error {

	relay, ok := object.(*model.Relay)

	if !ok {
		return derp.Internal("test", "unexpected object type")
	}

	relay.SetUpdated(note)

	if relay.IsNew() {
		relay.SetCreated(note)
	}

	encoded, err := bson.Marshal(relay)

	if err != nil {
		return err
	}

	for index, stored := range c.decodeAll() {
		if stored.RelayID == relay.RelayID {
			c.records[index] = encoded
			return nil
		}
	}

	c.records = append(c.records, encoded)
	return nil
}

// Delete marks the Relay deleted, the way data-mongo does
func (c *relayCollection) Delete(object data.Object, note string) error {
	object.SetDeleted(note)
	return c.Save(object, note)
}

// HardDelete implements the data.Collection interface. Unused by these tests.
func (c *relayCollection) HardDelete(exp.Expression) error {
	return derp.Internal("test", "unused")
}

// relayIterator walks a fixed slice of Relays. Implements data.Iterator.
type relayIterator struct {
	records []model.Relay
	index   int
}

// Next copies the next Relay into the target, returning FALSE when the list is exhausted
func (i *relayIterator) Next(target any) bool {

	if i.index >= len(i.records) {
		return false
	}

	relay, ok := target.(*model.Relay)

	if !ok {
		return false
	}

	*relay = i.records[i.index]
	i.index++

	return true
}

// Count returns the number of records this iterator walks
func (i *relayIterator) Count() int { return len(i.records) }

// Close releases this iterator. It holds nothing.
func (i *relayIterator) Close() error { return nil }

// Error returns the error encountered while iterating, of which there are none
func (i *relayIterator) Error() error { return nil }

// matchesRelay reports whether a Relay satisfies a criteria built from Equal and NotEqual
// predicates, which is every criteria the Relay service builds
func matchesRelay(criteria exp.Expression, relay model.Relay) bool {

	return criteria.Match(func(predicate exp.Predicate) bool {

		equals, supported := relayFieldEquals(predicate, relay)

		// RULE: An unsupported field or value type is never a match, whichever operator asked
		if !supported {
			return false
		}

		switch predicate.Operator {

		case exp.OperatorEqual:
			return equals

		case exp.OperatorNotEqual:
			return !equals

		default:
			return false
		}
	})
}

// relayFieldEquals compares a Relay against a single predicate, returning whether the values
// are equal and whether the field and value type were understood at all
func relayFieldEquals(predicate exp.Predicate, relay model.Relay) (bool, bool) {

	switch predicate.Field {

	case "_id":
		value, ok := predicate.Value.(primitive.ObjectID)
		return ok && relay.RelayID == value, ok

	case "inboxUrl":
		value, ok := predicate.Value.(string)
		return ok && relay.InboxURL == value, ok

	case "followActivityId":
		value, ok := predicate.Value.(string)
		return ok && relay.FollowActivityID == value, ok

	case "stateId":
		value, ok := predicate.Value.(string)
		return ok && relay.StateID.Value() == value, ok

	case "actorUrl":
		value, ok := predicate.Value.(string)
		return ok && relay.ActorURL == value, ok

	case "deleteDate":
		value, ok := predicate.Value.(int)
		return ok && relay.DeleteDate == int64(value), ok

	default:
		return false, false
	}
}

// relaySession hands out a single shared relayCollection, inside a post-commit spool
type relaySession struct {
	collection *relayCollection
	tasks      *postcommit.Tasks
	ctx        context.Context
}

// Collection implements the data.Session interface, returning this stub's single collection
func (s relaySession) Collection(string) data.Collection { return s.collection }

// Context implements the data.Session interface, carrying the post-commit spool
func (s relaySession) Context() context.Context { return s.ctx }

// Close implements the data.Session interface. The stub holds no resources to release.
func (s relaySession) Close() {}

// newTestRelayService returns a Relay service for https://example.com, and a session whose queued
// tasks the test can drain
func newTestRelayService() (*Relay, relaySession) {

	service := NewRelay()
	service.domainService = newTestDomainWithHost("https://example.com", "")
	service.queue = func() *queue.Queue { return nil }
	service.allowPrivateIPs = func() bool { return false }

	tasks := postcommit.NewTasks()

	session := relaySession{
		collection: &relayCollection{},
		tasks:      tasks,
		ctx:        postcommit.WithContext(context.Background(), tasks),
	}

	return &service, session
}

// drainRelayDeliveries returns the activity in every delivery the session queued, and requires
// each one to be a signed single-recipient delivery to the inbox, from the Application actor
func drainRelayDeliveries(t *testing.T, session relaySession, inboxURL string) []mapof.Any {

	t.Helper()

	result := make([]mapof.Any, 0)

	for _, task := range session.tasks.Drain() {

		require.Equal(t, sender.OutboxSendToSingleRecipient, task.Name)
		require.Equal(t, "https://example.com/@application", task.Arguments.GetString("actor"))
		require.Equal(t, inboxURL, task.Arguments.GetString("inbox"))

		activity := mapof.Any{}
		require.NoError(t, json.Unmarshal([]byte(task.Arguments.GetString("body")), &activity))
		require.Equal(t, "https://example.com/@application", activity.GetString(vocab.PropertyActor))

		result = append(result, activity)
	}

	return result
}

// loadRelay reloads a Relay the way the next request would see it
func loadRelay(t *testing.T, service *Relay, session relaySession, relayID primitive.ObjectID) model.Relay {

	t.Helper()

	relay := model.NewRelay()
	require.NoError(t, service.LoadByID(session, relayID, &relay))

	return relay
}

// switchRelay moves the switch through the schema, as the Relays page does
func switchRelay(t *testing.T, service *Relay, relay *model.Relay, isActive bool) {

	t.Helper()

	require.NoError(t, service.Schema().Set(relay, "isActive", isActive))
}

/******************************************
 * Tests
 ******************************************/

// TestRelay_SwitchingOnSendsOneFollow confirms that a new relay switched on sends a Follow of Public
func TestRelay_SwitchingOnSendsOneFollow(t *testing.T) {

	service, session := newTestRelayService()

	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	switchRelay(t, service, &relay, true)

	require.NoError(t, service.Save(session, &relay, "added"))

	deliveries := drainRelayDeliveries(t, session, "https://relay.example/inbox")
	require.Len(t, deliveries, 1)

	follow := deliveries[0]
	require.Equal(t, vocab.ActivityTypeFollow, follow.GetString(vocab.PropertyType))
	require.Equal(t, vocab.NamespaceActivityStreamsPublic, follow.GetString(vocab.PropertyObject))
	require.Equal(t, vocab.ContextTypeActivityStreams, follow.GetString(vocab.AtContext))
	require.NotContains(t, follow, vocab.PropertyTo, "Mastodon's relay Follow carries no `to`")
	require.True(t, strings.HasPrefix(follow.GetString(vocab.PropertyID), "https://example.com/@application/follow/"))

	// The stored record names the Follow it sent
	stored := loadRelay(t, service, session, relay.RelayID)
	require.Equal(t, model.RelayStatePending, stored.StateID.Value())
	require.Equal(t, follow.GetString(vocab.PropertyID), stored.FollowActivityID)
	require.NotZero(t, stored.StateDate)
	require.Equal(t, "relay.example", stored.Label, "the label defaults to the inbox host")
}

// TestRelay_SwitchingOffUndoesTheFollow confirms that switching off sends one Undo of the same Follow
func TestRelay_SwitchingOffUndoesTheFollow(t *testing.T) {

	service, session := newTestRelayService()

	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	switchRelay(t, service, &relay, true)
	require.NoError(t, service.Save(session, &relay, "added"))

	followID := drainRelayDeliveries(t, session, relay.InboxURL)[0].GetString(vocab.PropertyID)

	// The next request loads the record and switches it off
	stored := loadRelay(t, service, session, relay.RelayID)
	switchRelay(t, service, &stored, false)
	require.NoError(t, service.Save(session, &stored, "switched off"))

	deliveries := drainRelayDeliveries(t, session, relay.InboxURL)
	require.Len(t, deliveries, 1)

	undo := deliveries[0]
	require.Equal(t, vocab.ActivityTypeUndo, undo.GetString(vocab.PropertyType))
	require.True(t, strings.HasPrefix(undo.GetString(vocab.PropertyID), "https://example.com/@application/undo/"))

	embedded := undo.GetMap(vocab.PropertyObject)
	require.Equal(t, followID, embedded.GetString(vocab.PropertyID), "the Undo embeds the Follow it undoes")
	require.Equal(t, vocab.ActivityTypeFollow, embedded.GetString(vocab.PropertyType))
	require.Equal(t, vocab.NamespaceActivityStreamsPublic, embedded.GetString(vocab.PropertyObject))

	// The record stays, switched off, with no Follow on record
	stored = loadRelay(t, service, session, relay.RelayID)
	require.Equal(t, model.RelayStateOff, stored.StateID.Value())
	require.Empty(t, stored.FollowActivityID)
}

// TestRelay_SwitchingOnAgainMintsANewFollow confirms that an answer to an earlier Follow can never match a later one
func TestRelay_SwitchingOnAgainMintsANewFollow(t *testing.T) {

	service, session := newTestRelayService()

	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	switchRelay(t, service, &relay, true)
	require.NoError(t, service.Save(session, &relay, "on"))
	firstID := loadRelay(t, service, session, relay.RelayID).FollowActivityID

	stored := loadRelay(t, service, session, relay.RelayID)
	switchRelay(t, service, &stored, false)
	require.NoError(t, service.Save(session, &stored, "off"))

	stored = loadRelay(t, service, session, relay.RelayID)
	switchRelay(t, service, &stored, true)
	require.NoError(t, service.Save(session, &stored, "on again"))

	secondID := loadRelay(t, service, session, relay.RelayID).FollowActivityID

	require.NotEmpty(t, secondID)
	require.NotEqual(t, firstID, secondID)
	require.Len(t, drainRelayDeliveries(t, session, relay.InboxURL), 3, "Follow, Undo, Follow")
}

// TestRelay_SaveWithoutASwitchSendsNothing confirms that editing a label never resends anything
func TestRelay_SaveWithoutASwitchSendsNothing(t *testing.T) {

	service, session := newTestRelayService()

	// A relay added switched off sends nothing
	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	require.NoError(t, service.Save(session, &relay, "added"))
	require.Empty(t, drainRelayDeliveries(t, session, relay.InboxURL))

	// Switch it on, then rename it in a later request
	stored := loadRelay(t, service, session, relay.RelayID)
	switchRelay(t, service, &stored, true)
	require.NoError(t, service.Save(session, &stored, "on"))
	require.Len(t, drainRelayDeliveries(t, session, relay.InboxURL), 1)

	stored = loadRelay(t, service, session, relay.RelayID)
	followID := stored.FollowActivityID
	stored.Label = "Renamed"
	switchRelay(t, service, &stored, true)
	require.NoError(t, service.Save(session, &stored, "renamed"))

	require.Empty(t, drainRelayDeliveries(t, session, relay.InboxURL))
	require.Equal(t, followID, loadRelay(t, service, session, relay.RelayID).FollowActivityID)
}

// TestRelay_SwitchingOffWithNoFollowSendsNothing confirms that a relay never sent a Follow is never sent an Undo
func TestRelay_SwitchingOffWithNoFollowSendsNothing(t *testing.T) {

	service, session := newTestRelayService()

	// An accepted relay whose Follow ID is missing, as a hand-repaired row might be
	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	switchRelay(t, service, &relay, true)
	require.NoError(t, service.Save(session, &relay, "on"))

	stored := loadRelay(t, service, session, relay.RelayID)
	require.NoError(t, service.SetStatusAccepted(session, &stored, "https://relay.example/actor"))

	stored = loadRelay(t, service, session, relay.RelayID)
	stored.FollowActivityID = ""
	require.NoError(t, service.Save(session, &stored, "Follow ID removed by hand"))

	// Only the Follow has been sent so far
	require.Len(t, drainRelayDeliveries(t, session, relay.InboxURL), 1)

	stored = loadRelay(t, service, session, relay.RelayID)
	switchRelay(t, service, &stored, false)
	require.NoError(t, service.Save(session, &stored, "off"))

	require.Empty(t, drainRelayDeliveries(t, session, relay.InboxURL))
	require.Equal(t, model.RelayStateOff, loadRelay(t, service, session, relay.RelayID).StateID.Value())
}

// TestRelay_SaveRequiresAnHTTPSInbox confirms that nothing is stored or sent for an inbox that cannot take a signed Follow
func TestRelay_SaveRequiresAnHTTPSInbox(t *testing.T) {

	for _, inbox := range []string{"", "relay.example", "http://relay.example/inbox", "https://relay.example/inbox?token=1"} {

		service, session := newTestRelayService()

		relay := service.New()
		relay.InboxURL = inbox
		switchRelay(t, service, &relay, true)

		err := service.Save(session, &relay, "added")

		require.Error(t, err, "%q", inbox)
		require.True(t, derp.IsValidation(err), "%q", inbox)
		require.Empty(t, session.collection.records)
		require.Empty(t, session.tasks.Drain())
	}
}

// TestIsRelayInboxURL pins which inbox URLs a relay may have
func TestIsRelayInboxURL(t *testing.T) {

	table := map[string]bool{
		"https://relay.example/inbox":                        true,
		"https://relay.example:8443/inbox":                   true,
		"https://relay.example":                              true,
		"https://relay.example/actor/inbox/":                 true,
		"":                                                   false,
		"relay.example/inbox":                                false,
		"http://relay.example/inbox":                         false,
		"HTTPS://relay.example/inbox":                        true,
		"ftp://relay.example/inbox":                          false,
		"https:///inbox":                                     false,
		"https:relay.example/inbox":                          false,
		"https://user@relay.example/inbox":                   false,
		"https://user:secret@relay.example/inbox":            false,
		"https://relay.example/inbox?token=1":                false,
		"https://relay.example/inbox?":                       false,
		"https://relay.example/inbox#fragment":               false,
		"https://relay.example/\x00inbox":                    false,
		"https://relay.example/" + strings.Repeat("a", 1024): false,
	}

	for value, expected := range table {
		require.Equal(t, expected, isRelayInboxURL(value), "%q", value)
	}
}

// FuzzIsRelayInboxURL confirms that an accepted inbox is always an https URL with a host and nothing extra
func FuzzIsRelayInboxURL(f *testing.F) {

	f.Add("https://relay.example/inbox")
	f.Add("https://user@relay.example/inbox")
	f.Add("https://relay.example/inbox?x#y")
	f.Add("http://relay.example")
	f.Add("https:relay.example")
	f.Add("\xff\xfe")

	f.Fuzz(func(t *testing.T, value string) {

		if !isRelayInboxURL(value) {
			return
		}

		parsed, err := url.Parse(value)
		require.NoError(t, err)
		require.Equal(t, "https", parsed.Scheme)
		require.NotEmpty(t, parsed.Hostname())
		require.Nil(t, parsed.User)
		require.Empty(t, parsed.RawQuery)
		require.Empty(t, parsed.Fragment)
		require.LessOrEqual(t, len(value), relayInboxMaxLength)
	})
}

// TestRelay_SaveTrimsTheInbox confirms that pasted whitespace does not make a second copy of a relay
func TestRelay_SaveTrimsTheInbox(t *testing.T) {

	service, session := newTestRelayService()

	relay := service.New()
	relay.InboxURL = "  https://relay.example/inbox\n"
	require.NoError(t, service.Save(session, &relay, "added"))

	require.Equal(t, "https://relay.example/inbox", loadRelay(t, service, session, relay.RelayID).InboxURL)
}

// TestRelay_SaveRefusesADuplicateInbox confirms that a domain cannot add one relay twice
func TestRelay_SaveRefusesADuplicateInbox(t *testing.T) {

	service, session := newTestRelayService()

	first := service.New()
	first.InboxURL = "https://relay.example/inbox"
	require.NoError(t, service.Save(session, &first, "added"))

	second := service.New()
	second.InboxURL = "https://relay.example/inbox"
	switchRelay(t, service, &second, true)

	err := service.Save(session, &second, "added again")
	require.Error(t, err)
	require.True(t, derp.IsValidation(err), "a form must show this inline, got %v", err)
	require.Equal(t, "This relay has already been added", derp.RootMessage(err))
	require.Len(t, session.collection.records, 1)
	require.Empty(t, session.tasks.Drain())

	// The first can still be saved, because it does not conflict with itself
	require.NoError(t, service.Save(session, &first, "renamed"))

	// A deleted relay frees its inbox for a new record
	require.NoError(t, service.Delete(session, &first, "removed"))
	require.NoError(t, service.Save(session, &second, "added after the first was removed"))
}

// TestRelay_DeleteUndoesTheFollowFirst confirms that deleting a relay that is on unsubscribes from it
func TestRelay_DeleteUndoesTheFollowFirst(t *testing.T) {

	service, session := newTestRelayService()

	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	switchRelay(t, service, &relay, true)
	require.NoError(t, service.Save(session, &relay, "on"))
	followID := drainRelayDeliveries(t, session, relay.InboxURL)[0].GetString(vocab.PropertyID)

	stored := loadRelay(t, service, session, relay.RelayID)
	require.NoError(t, service.Delete(session, &stored, "removed"))

	deliveries := drainRelayDeliveries(t, session, relay.InboxURL)
	require.Len(t, deliveries, 1)
	require.Equal(t, vocab.ActivityTypeUndo, deliveries[0].GetString(vocab.PropertyType))
	require.Equal(t, followID, deliveries[0].GetMap(vocab.PropertyObject).GetString(vocab.PropertyID))

	// The record is gone from every read
	err := service.LoadByID(session, relay.RelayID, &stored)
	require.True(t, derp.IsNotFound(err))

	// Its stored copy is off, so the recycle bin holds no live subscription
	deleted := session.collection.decodeAll()[0]
	require.Equal(t, model.RelayStateOff, deleted.StateID.Value())
	require.NotZero(t, deleted.DeleteDate)
}

// TestRelay_DeleteWhileOffSendsNothing confirms that a relay that was never on is deleted quietly
func TestRelay_DeleteWhileOffSendsNothing(t *testing.T) {

	service, session := newTestRelayService()

	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	require.NoError(t, service.Save(session, &relay, "added"))

	stored := loadRelay(t, service, session, relay.RelayID)
	require.NoError(t, service.Delete(session, &stored, "removed"))

	require.Empty(t, session.tasks.Drain())
}

// TestRelay_SetStatusGuards pins the three answers that change nothing without reaching the database
func TestRelay_SetStatusGuards(t *testing.T) {

	service, session := newTestRelayService()

	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	switchRelay(t, service, &relay, true)
	require.NoError(t, service.Save(session, &relay, "on"))
	stored := loadRelay(t, service, session, relay.RelayID)

	// RULE: An empty ID would otherwise match every relay that is switched off
	err := answerRelay(service, session, model.RelayStateAccepted, "", "https://relay.example/actor")
	require.True(t, derp.IsBadRequest(err))

	// An answer to a Follow this domain no longer has on record changes nothing
	require.NoError(t, answerRelay(service, session, model.RelayStateAccepted, "https://example.com/@application/follow/old", "https://relay.example/actor"))
	require.NoError(t, answerRelay(service, session, model.RelayStateRejected, "https://example.com/@application/follow/old", "https://relay.example/actor"))

	// An answer signed by another host is refused
	err = answerRelay(service, session, model.RelayStateAccepted, stored.FollowActivityID, "https://elsewhere.example/actor")
	require.True(t, derp.IsForbidden(err))

	err = answerRelay(service, session, model.RelayStateRejected, stored.FollowActivityID, "not a url")
	require.True(t, derp.IsForbidden(err))

	require.Equal(t, model.RelayStatePending, loadRelay(t, service, session, relay.RelayID).StateID.Value())
}

// TestRelay_QueriesByState confirms which relays each query returns
func TestRelay_QueriesByState(t *testing.T) {

	service, session := newTestRelayService()

	save := func(label string, inbox string, state string) {
		relay := service.New()
		relay.Label = label
		relay.InboxURL = inbox
		require.NoError(t, service.Save(session, &relay, "added"))

		if state == model.RelayStateOff {
			return
		}

		// Every other state is reached the way a domain reaches it: switched on, then answered
		stored := loadRelay(t, service, session, relay.RelayID)
		switchRelay(t, service, &stored, true)
		require.NoError(t, service.Save(session, &stored, "on"))

		if state == model.RelayStateAccepted {
			stored = loadRelay(t, service, session, relay.RelayID)
			require.NoError(t, service.SetStatusAccepted(session, &stored, inbox))
		}
	}

	save("Charlie", "https://c.example/inbox", model.RelayStateAccepted)
	save("Alpha", "https://a.example/inbox", model.RelayStateOff)
	save("Bravo", "https://b.example/inbox", model.RelayStatePending)
	save("Delta", "https://d.example/inbox", model.RelayStateAccepted)

	all, err := service.QueryAll(session)
	require.NoError(t, err)
	require.Equal(t, []string{"Alpha", "Bravo", "Charlie", "Delta"}, relayLabels(all))

	accepted := make([]string, 0)
	for relay := range service.RangeAccepted(session) {
		accepted = append(accepted, relay.Label)
	}
	require.Equal(t, []string{"Charlie", "Delta"}, accepted)

	active := make([]string, 0)
	for relay := range service.RangeActive(session) {
		active = append(active, relay.Label)
	}
	require.Equal(t, []string{"Charlie", "Bravo", "Delta"}, active)
}

// relayLabels returns the label of every Relay, in order
func relayLabels(relays []model.Relay) []string {

	result := make([]string, 0, len(relays))

	for _, relay := range relays {
		result = append(result, relay.Label)
	}

	return result
}

// TestRelay_UnsubscribeAll confirms that deleting a domain sends every live relay an Undo, and keeps going past failures
func TestRelay_UnsubscribeAll(t *testing.T) {

	service, session := newTestRelayService()

	add := func(inbox string, isActive bool) model.Relay {
		relay := service.New()
		relay.InboxURL = inbox
		switchRelay(t, service, &relay, isActive)
		require.NoError(t, service.Save(session, &relay, "added"))
		return loadRelay(t, service, session, relay.RelayID)
	}

	failing := add("https://failing.example/inbox", true)
	working := add("https://working.example/inbox", true)
	add("https://off.example/inbox", false)
	_ = session.tasks.Drain() // The Follows are not what this test checks

	delivered := make([]mapof.Any, 0)

	service.unsubscribeAll(session, func(args mapof.Any) queue.Result {
		delivered = append(delivered, args)

		if args.GetString("inbox") == failing.InboxURL {
			return queue.Error(errors.New("connection refused"))
		}

		return queue.Success()
	})

	// Both live relays were tried, and the one that is off was not
	require.Len(t, delivered, 2)
	require.Equal(t, failing.InboxURL, delivered[0].GetString("inbox"))
	require.Equal(t, working.InboxURL, delivered[1].GetString("inbox"))

	undo := mapof.Any{}
	require.NoError(t, json.Unmarshal([]byte(delivered[1].GetString("body")), &undo))
	require.Equal(t, vocab.ActivityTypeUndo, undo.GetString(vocab.PropertyType))
	require.Equal(t, working.FollowActivityID, undo.GetMap(vocab.PropertyObject).GetString(vocab.PropertyID))
	require.Equal(t, "https://example.com/@application", delivered[1].GetString("actor"))

	// Nothing went through the queue, which will be gone with the domain
	require.Empty(t, session.tasks.Drain())
}

// TestRelay_AnswerMustComeFromTheRelaysOrigin confirms that an answer is taken only from an actor
// on the same scheme, host, and port as the relay's inbox
func TestRelay_AnswerMustComeFromTheRelaysOrigin(t *testing.T) {

	// answer switches a new relay on, and returns the error from an Accept signed by the actor
	answer := func(t *testing.T, actorURL string) error {

		t.Helper()

		service, session := newTestRelayService()

		relay := service.New()
		relay.InboxURL = "https://relay.example/inbox"
		switchRelay(t, service, &relay, true)
		require.NoError(t, service.Save(session, &relay, "on"))

		stored := loadRelay(t, service, session, relay.RelayID)
		return answerRelay(service, session, model.RelayStateAccepted, stored.FollowActivityID, actorURL)
	}

	// The same origin, however it is spelled
	require.NoError(t, answer(t, "https://relay.example/actor"))
	require.NoError(t, answer(t, "https://RELAY.example/actor"))
	require.NoError(t, answer(t, "https://relay.example:443/actor"))

	// RULE: Another scheme or another port is another origin, even on the relay's own host
	for _, actorURL := range []string{
		"http://relay.example/actor",
		"https://relay.example:8443/actor",
		"http://relay.example:8080/actor",
		"https://other.example/actor",
		"https://sub.relay.example/actor",
		"/actor",
		"://bad",
		"",
	} {
		require.True(t, derp.IsForbidden(answer(t, actorURL)), actorURL)
	}
}

// TestRelay_SecondSaveSendsNothing confirms that saving the same copy twice sends one Follow, and
// keeps the ID of the Follow that was sent
func TestRelay_SecondSaveSendsNothing(t *testing.T) {

	service, session := newTestRelayService()

	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	switchRelay(t, service, &relay, true)

	require.NoError(t, service.Save(session, &relay, "on"))
	followID := relay.FollowActivityID
	require.NotEmpty(t, followID)
	require.Len(t, drainRelayDeliveries(t, session, "https://relay.example/inbox"), 1)

	// RULE: The saved state is the baseline, so the same copy has no move left to make
	require.True(t, relay.StateID.NotChanged())
	require.NoError(t, service.Save(session, &relay, "again"))
	require.Empty(t, drainRelayDeliveries(t, session, "https://relay.example/inbox"))
	require.Equal(t, followID, relay.FollowActivityID)

	stored := loadRelay(t, service, session, relay.RelayID)
	require.Equal(t, model.RelayStatePending, stored.StateID.Value())
	require.Equal(t, followID, stored.FollowActivityID)
}

// TestRelay_SaveThenDeleteUndoesTheFollow confirms that deleting the copy that was just switched
// on still sends the Undo of its Follow
func TestRelay_SaveThenDeleteUndoesTheFollow(t *testing.T) {

	service, session := newTestRelayService()

	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	switchRelay(t, service, &relay, true)

	require.NoError(t, service.Save(session, &relay, "on"))
	require.Len(t, drainRelayDeliveries(t, session, "https://relay.example/inbox"), 1)

	require.NoError(t, service.Delete(session, &relay, "removed"))

	deliveries := drainRelayDeliveries(t, session, "https://relay.example/inbox")
	require.Len(t, deliveries, 1)
	require.Equal(t, vocab.ActivityTypeUndo, deliveries[0].GetString(vocab.PropertyType))
}

// TestRelay_ObjectMethods confirms the generic methods that builders reach the service through
func TestRelay_ObjectMethods(t *testing.T) {

	service, session := newTestRelayService()

	object := service.ObjectNew()
	relay, ok := object.(*model.Relay)
	require.True(t, ok)
	relay.InboxURL = "https://relay.example/inbox"

	require.Equal(t, "Relay", service.ObjectType())
	require.Equal(t, relay.RelayID, service.ObjectID(relay))
	require.Equal(t, primitive.NilObjectID, service.ObjectID(&model.Rule{}))

	require.NoError(t, service.ObjectSave(session, relay, "added"))

	loaded, err := service.ObjectLoad(session, exp.Equal("_id", relay.RelayID))
	require.NoError(t, err)
	require.Equal(t, relay.RelayID, service.ObjectID(loaded))

	result := make([]model.Relay, 0)
	require.NoError(t, service.ObjectQuery(session, &result, exp.All()))
	require.Len(t, result, 1)

	require.Error(t, service.ObjectSave(session, &model.Rule{}, "wrong type"))
	require.Error(t, service.ObjectDelete(session, &model.Rule{}, "wrong type"))
	require.True(t, derp.IsUnauthorized(service.ObjectUserCan(relay, model.NewAuthorization(), "view")))

	require.NoError(t, service.ObjectDelete(session, loaded, "removed"))
	_, err = service.ObjectLoad(session, exp.Equal("_id", relay.RelayID))
	require.True(t, derp.IsNotFound(err))
}

// TestRelay_StaleCopyKeepsTheRelaysAnswer confirms that saving a copy loaded before the relay answered keeps the answer
func TestRelay_StaleCopyKeepsTheRelaysAnswer(t *testing.T) {

	service, session := newTestRelayService()

	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	switchRelay(t, service, &relay, true)
	require.NoError(t, service.Save(session, &relay, "on"))

	// The owner opens the edit form while the relay is still answering
	stale := loadRelay(t, service, session, relay.RelayID)

	// The relay accepts, written here by hand because SetStatusAccepted needs a real database
	answered := loadRelay(t, service, session, relay.RelayID)
	answered.StateID.Set(model.RelayStateAccepted)
	answered.ActorURL = "https://relay.example/actor"
	require.NoError(t, service.Save(session, &answered, "accepted"))
	_ = session.tasks.Drain() // Only the save below is under test

	// The owner saves a new label from the stale copy
	stale.Label = "Renamed"
	require.NoError(t, service.Save(session, &stale, "renamed"))

	stored := loadRelay(t, service, session, relay.RelayID)
	require.Equal(t, "Renamed", stored.Label)
	require.Equal(t, model.RelayStateAccepted, stored.StateID.Value())
	require.Equal(t, "https://relay.example/actor", stored.ActorURL)
	require.Empty(t, session.tasks.Drain())

	// Switching off from a stale copy still switches off
	stale = loadRelay(t, service, session, relay.RelayID)
	switchRelay(t, service, &stale, false)
	require.NoError(t, service.Save(session, &stale, "off"))
	require.Equal(t, model.RelayStateOff, loadRelay(t, service, session, relay.RelayID).StateID.Value())
}

// TestRelay_StaleCopyKeepsTheRelaysReject confirms that saving a copy loaded before the relay
// refused does not bring the rejected Follow back, and that switching off then sends no Undo
func TestRelay_StaleCopyKeepsTheRelaysReject(t *testing.T) {

	service, session := newTestRelayService()

	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	switchRelay(t, service, &relay, true)
	require.NoError(t, service.Save(session, &relay, "on"))

	// The owner opens the edit form while the relay is still answering
	stale := loadRelay(t, service, session, relay.RelayID)
	require.NotEmpty(t, stale.FollowActivityID)

	// The relay refuses, written here by hand because SetStatusRejected needs a real database
	answered := loadRelay(t, service, session, relay.RelayID)
	answered.StateID.Set(model.RelayStateRejected)
	answered.ActorURL = "https://relay.example/actor"
	answered.FollowActivityID = ""
	require.NoError(t, service.Save(session, &answered, "rejected"))
	_ = session.tasks.Drain() // Only the saves below are under test

	// The owner saves a new label from the stale copy
	stale.Label = "Renamed"
	require.NoError(t, service.Save(session, &stale, "renamed"))

	stored := loadRelay(t, service, session, relay.RelayID)
	require.Equal(t, "Renamed", stored.Label)
	require.Equal(t, model.RelayStateRejected, stored.StateID.Value())
	require.Empty(t, stored.FollowActivityID)
	require.Empty(t, session.tasks.Drain())

	// Switching a rejected relay off has no Follow to undo
	switchRelay(t, service, &stored, false)
	require.NoError(t, service.Save(session, &stored, "off"))
	require.Equal(t, model.RelayStateOff, loadRelay(t, service, session, relay.RelayID).StateID.Value())
	require.Empty(t, session.tasks.Drain())
}

// TestRelay_IsAModelService confirms that builders can reach the Relay service through the generic interface
func TestRelay_IsAModelService(t *testing.T) {

	service, session := newTestRelayService()
	var modelService ModelService = service

	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	require.NoError(t, service.Save(session, &relay, "added"))

	count, err := modelService.Count(session, exp.All())
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
}

// storeCatalogRelay writes a catalog relay straight into the session's collection, as SyncCatalog does
func storeCatalogRelay(t *testing.T, session relaySession, inboxURL string) model.Relay {

	t.Helper()

	relay := model.NewRelay()
	relay.InboxURL = inboxURL
	relay.Label = relay.InboxHost()
	require.NoError(t, session.collection.Save(&relay, "Added from the relay catalog"))

	return relay
}

// TestRelay_SaveFlagsCustomRelays marks every relay that Save creates custom, and never moves a catalog relay
func TestRelay_SaveFlagsCustomRelays(t *testing.T) {

	service, session := newTestRelayService()

	// A caller cannot create a catalog relay through Save
	custom := service.New()
	custom.InboxURL = "https://custom.example/inbox"
	custom.IsCustom = false
	require.NoError(t, service.Save(session, &custom, "added by hand"))
	require.True(t, loadRelay(t, service, session, custom.RelayID).IsCustom)

	// A catalog relay stays one through a save
	listed := storeCatalogRelay(t, session, "https://listed.example/inbox")
	stored := loadRelay(t, service, session, listed.RelayID)
	require.NoError(t, service.Save(session, &stored, "switched"))
	require.False(t, loadRelay(t, service, session, listed.RelayID).IsCustom)

	// RULE: A catalog inbox typed into the add form is refused, because the catalog already holds it
	duplicate := service.New()
	duplicate.InboxURL = "https://listed.example/inbox"
	require.True(t, derp.IsValidation(service.Save(session, &duplicate, "added by hand")))
}

// TestRelay_SaveKeepsCatalogRelaysLabelledByHost renames only custom relays
func TestRelay_SaveKeepsCatalogRelaysLabelledByHost(t *testing.T) {

	service, session := newTestRelayService()

	listed := storeCatalogRelay(t, session, "https://listed.example/inbox")
	stored := loadRelay(t, service, session, listed.RelayID)
	stored.Label = "Renamed"
	require.NoError(t, service.Save(session, &stored, "renamed"))
	require.Equal(t, "listed.example", loadRelay(t, service, session, listed.RelayID).Label)

	custom := service.New()
	custom.InboxURL = "https://custom.example/inbox"
	custom.Label = "My Relay"
	require.NoError(t, service.Save(session, &custom, "added"))
	require.Equal(t, "My Relay", loadRelay(t, service, session, custom.RelayID).Label)
}

// TestRelay_DeleteRefusesCatalogRelays leaves a catalog relay saved, subscribed, and silent when asked to delete it
func TestRelay_DeleteRefusesCatalogRelays(t *testing.T) {

	service, session := newTestRelayService()

	listed := storeCatalogRelay(t, session, "https://listed.example/inbox")
	relay := loadRelay(t, service, session, listed.RelayID)
	switchRelay(t, service, &relay, true)
	require.NoError(t, service.Save(session, &relay, "on"))
	_ = session.tasks.Drain() // Only the delete below is under test

	stored := loadRelay(t, service, session, relay.RelayID)
	err := service.Delete(session, &stored, "removed")

	require.True(t, derp.IsBadRequest(err), "a catalog relay must not be deleted, got %v", err)
	require.Empty(t, session.tasks.Drain(), "a refused delete sends no Undo")

	kept := loadRelay(t, service, session, relay.RelayID)
	require.Equal(t, model.RelayStatePending, kept.StateID.Value())
	require.Zero(t, kept.DeleteDate)
}

// TestRelay_IsAccepted confirms that only the actor of a relay that accepted this domain's
// Follow counts as followed
func TestRelay_IsAccepted(t *testing.T) {

	const actorURL = "https://relay.example/actor"

	service, session := newTestRelayService()

	// newRelay saves a switched-on Relay, then writes the state and actor an answer would leave
	newRelay := func(inboxURL string, stateID string, actor string) model.Relay {
		relay := service.New()
		relay.InboxURL = inboxURL
		switchRelay(t, service, &relay, true)
		require.NoError(t, service.Save(session, &relay, "on"))

		stored := loadRelay(t, service, session, relay.RelayID)
		stored.StateID.Set(stateID)
		stored.ActorURL = actor
		require.NoError(t, session.collection.Save(&stored, "answered"))

		return stored
	}

	isAccepted := func(actor string) bool {
		result, err := service.IsAccepted(session, actor)
		require.NoError(t, err)
		return result
	}

	// Nothing is followed until a relay accepts
	require.False(t, isAccepted(actorURL))

	pending := newRelay("https://pending.example/inbox", model.RelayStatePending, "")
	require.Empty(t, pending.ActorURL)

	// RULE: An empty sender never matches the relays that have no actor on record yet
	require.False(t, isAccepted(""))

	accepted := newRelay("https://relay.example/inbox", model.RelayStateAccepted, actorURL)
	newRelay("https://rejected.example/inbox", model.RelayStateRejected, "https://rejected.example/actor")
	newRelay("https://off.example/inbox", model.RelayStateOff, "https://off.example/actor")

	require.True(t, isAccepted(actorURL))

	// The match is on the whole actor URL, and on nothing else about the relay
	require.False(t, isAccepted("https://relay.example/inbox"))
	require.False(t, isAccepted("https://relay.example/actor/"))
	require.False(t, isAccepted("https://relay.example/ACTOR"))
	require.False(t, isAccepted("https://relay.example"))
	require.False(t, isAccepted("https://rejected.example/actor"))
	require.False(t, isAccepted("https://off.example/actor"))
	require.False(t, isAccepted("https://stranger.example/actor"))

	// A relay that is deleted is no longer followed
	require.NoError(t, service.Delete(session, &accepted, "deleted"))
	require.False(t, isAccepted(actorURL))
}

// FuzzRelay_IsAccepted confirms that no sender but the accepted relay's own actor is ever
// reported as followed, and that no value makes the check fail
func FuzzRelay_IsAccepted(f *testing.F) {

	const actorURL = "https://relay.example/actor"

	f.Add(actorURL)
	f.Add("")
	f.Add("https://relay.example/actor#main-key")
	f.Add("https://relay.example/actor\x00")
	f.Add("$ne")
	f.Add(`{"$gt":""}`)

	f.Fuzz(func(t *testing.T, sender string) {

		service, session := newTestRelayService()

		relay := service.New()
		relay.InboxURL = "https://relay.example/inbox"
		relay.StateID.Set(model.RelayStateAccepted)
		relay.ActorURL = actorURL
		require.NoError(t, session.collection.Save(&relay, "accepted"))

		pending := service.New()
		pending.InboxURL = "https://pending.example/inbox"
		pending.StateID.Set(model.RelayStatePending)
		require.NoError(t, session.collection.Save(&pending, "pending"))

		result, err := service.IsAccepted(session, sender)
		require.NoError(t, err)
		require.Equal(t, sender == actorURL, result)
	})
}

// answerRelay records a relay's answer the way the Application inbox does: it loads the Relay by
// the Follow's ID, and an answer to a Follow that is not on record changes nothing
func answerRelay(service *Relay, session data.Session, stateID string, followActivityID string, actorURL string) error {

	relay := model.NewRelay()

	if err := service.LoadByFollowActivityID(session, followActivityID, &relay); err != nil {

		if derp.IsNotFound(err) {
			return nil
		}

		return err
	}

	if stateID == model.RelayStateRejected {
		return service.SetStatusRejected(session, &relay, actorURL)
	}

	return service.SetStatusAccepted(session, &relay, actorURL)
}

// TestRelay_CalcTransition walks every move a Relay's state could make, and confirms which are
// allowed, what each sends, and what each does to the Follow on record
func TestRelay_CalcTransition(t *testing.T) {

	const followID = "https://example.com/@application/follow/1"

	states := []string{model.RelayStateOff, model.RelayStatePending, model.RelayStateAccepted, model.RelayStateRejected}

	// Every move that is not listed here must be refused
	allowed := map[delta.Transition[string]]struct {
		sends      string // Type of the activity that the move sends the relay, if any
		keepsID    bool   // TRUE if the Follow's ID is the same afterwards
		mintsNewID bool   // TRUE if the move makes a new Follow
	}{
		delta.NewTransition(model.RelayStateOff, model.RelayStatePending):       {sends: vocab.ActivityTypeFollow, mintsNewID: true},
		delta.NewTransition(model.RelayStatePending, model.RelayStateOff):       {sends: vocab.ActivityTypeUndo},
		delta.NewTransition(model.RelayStateAccepted, model.RelayStateOff):      {sends: vocab.ActivityTypeUndo},
		delta.NewTransition(model.RelayStateRejected, model.RelayStateOff):      {sends: vocab.ActivityTypeUndo},
		delta.NewTransition(model.RelayStatePending, model.RelayStateAccepted):  {keepsID: true},
		delta.NewTransition(model.RelayStatePending, model.RelayStateRejected):  {},
		delta.NewTransition(model.RelayStateAccepted, model.RelayStateRejected): {},
	}

	for _, from := range states {
		for _, to := range states {
			t.Run(from+" to "+to, func(t *testing.T) {

				service, _ := newTestRelayService()

				relay := service.New()
				relay.InboxURL = "https://relay.example/inbox"
				relay.StateID = delta.NewString(from)
				relay.FollowActivityID = followID
				relay.StateID.Set(to)

				activity, err := service.calcTransition(&relay)

				// A state that has not moved is always allowed, and does nothing
				if from == to {
					require.NoError(t, err)
					require.Empty(t, activity)
					require.Equal(t, followID, relay.FollowActivityID)
					return
				}

				want, isAllowed := allowed[delta.NewTransition(from, to)]

				if !isAllowed {
					require.True(t, derp.IsBadRequest(err), "this move must be refused")
					require.Empty(t, activity)
					require.Equal(t, followID, relay.FollowActivityID, "a refused move changes nothing")
					return
				}

				require.NoError(t, err)
				require.Equal(t, want.sends, activity.GetString(vocab.PropertyType))
				require.NotZero(t, relay.StateDate)

				switch {
				case want.keepsID:
					require.Equal(t, followID, relay.FollowActivityID)
				case want.mintsNewID:
					require.NotEmpty(t, relay.FollowActivityID)
					require.NotEqual(t, followID, relay.FollowActivityID)
				default:
					require.Empty(t, relay.FollowActivityID)
				}
			})
		}
	}
}

// TestRelay_SaveRefusesAMoveItsStateCannotMake confirms that the rule reaches the record through
// Save, so an Accept cannot follow a Reject whoever asks for it
func TestRelay_SaveRefusesAMoveItsStateCannotMake(t *testing.T) {

	service, session := newTestRelayService()

	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	switchRelay(t, service, &relay, true)
	require.NoError(t, service.Save(session, &relay, "on"))

	pending := loadRelay(t, service, session, relay.RelayID)
	require.NoError(t, service.SetStatusRejected(session, &pending, "https://relay.example/actor"))

	// A copy loaded after the Reject cannot be accepted, even by a caller that holds it
	rejected := loadRelay(t, service, session, relay.RelayID)
	require.Empty(t, rejected.FollowActivityID)

	err := service.SetStatusAccepted(session, &rejected, "https://relay.example/actor")
	require.True(t, derp.IsBadRequest(err))
	require.Equal(t, model.RelayStateRejected, loadRelay(t, service, session, relay.RelayID).StateID.Value())

	// A second Reject changes nothing, and is not an error
	again := loadRelay(t, service, session, relay.RelayID)
	require.NoError(t, service.SetStatusRejected(session, &again, "https://relay.example/actor"))

	// A relay that is switched off was never asked, so it cannot answer
	off := service.New()
	off.InboxURL = "https://off.example/inbox"
	require.NoError(t, service.Save(session, &off, "added"))

	stored := loadRelay(t, service, session, off.RelayID)
	require.True(t, derp.IsBadRequest(service.SetStatusAccepted(session, &stored, "https://off.example/actor")))
}
