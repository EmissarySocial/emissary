package activitypub_user

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// unaddressedActivity returns an activity of the provided type, carrying the provided properties
// and no addressing beyond them
func unaddressedActivity(activityType string, properties mapof.Any) streams.Document {

	value := mapof.Any{
		vocab.PropertyType:   activityType,
		vocab.PropertyActor:  "https://this.example/@alice",
		vocab.PropertyObject: "https://remote.example/notes/1",
	}

	for name, property := range properties {
		value[name] = property
	}

	return streams.NewDocument(value)
}

// TestOutboxWildcard_RefusesUnaddressedActivity verifies that an activity naming no recipient is
// refused as a bad request, before anything is stored or written to the response
func TestOutboxWildcard_RefusesUnaddressedActivity(t *testing.T) {

	// O2: a Mastodon-shaped Like, Follow, Undo, Accept, Block or Move carries no `to`, and was stored
	// and delivered to no one. The Context has no factory, so storing it would nil-panic the test.
	activityTypes := []string{
		vocab.ActivityTypeLike,
		vocab.ActivityTypeFollow,
		vocab.ActivityTypeUndo,
		vocab.ActivityTypeAccept,
		vocab.ActivityTypeReject,
		vocab.ActivityTypeBlock,
		vocab.ActivityTypeMove,
		vocab.ActivityTypeAnnounce,
	}

	for _, activityType := range activityTypes {

		context, recorder := newResponseContext()
		err := outbox_Wildcard(context, unaddressedActivity(activityType, nil))

		require.True(t, derp.IsBadRequest(err), "%s: want BadRequest, got %v", activityType, err)
		require.False(t, context.context.Response().Committed, "%s: nothing is written for a refusal", activityType)
		require.Empty(t, recorder.Header().Get("X-Activity-Id"), "%s: no activity was stored", activityType)
	}
}

// TestRequireRecipients verifies which addressing names a recipient that delivery can reach
func TestRequireRecipients(t *testing.T) {

	// test checks whether one set of properties is accepted
	test := func(name string, properties mapof.Any, accepted bool) {
		t.Run(name, func(t *testing.T) {

			err := requireRecipients(unaddressedActivity(vocab.ActivityTypeLike, properties))

			if accepted {
				require.NoError(t, err)
				return
			}

			require.True(t, derp.IsBadRequest(err), "want BadRequest, got %v", err)
		})
	}

	// Each addressing property counts on its own
	test("to", mapof.Any{vocab.PropertyTo: "https://remote.example/@bob"}, true)
	test("cc", mapof.Any{vocab.PropertyCC: []string{"https://remote.example/@bob"}}, true)
	test("bto", mapof.Any{vocab.PropertyBTo: []any{"https://remote.example/@bob"}}, true)
	test("bcc", mapof.Any{vocab.PropertyBCC: "https://remote.example/@bob"}, true)
	test("Public alone", mapof.Any{vocab.PropertyTo: vocab.NamespaceActivityStreamsPublic}, true)
	test("recipient as an object", mapof.Any{vocab.PropertyTo: []any{mapof.Any{vocab.PropertyID: "https://remote.example/@bob"}}}, true)
	test("one real recipient among empty ones", mapof.Any{vocab.PropertyTo: []any{"", nil}, vocab.PropertyCC: "https://remote.example/@bob"}, true)

	// Addressing that names no one is refused
	test("no addressing", nil, false)
	test("empty string", mapof.Any{vocab.PropertyTo: ""}, false)
	test("empty list", mapof.Any{vocab.PropertyTo: []string{}, vocab.PropertyCC: []any{}}, false)
	test("list of empty strings", mapof.Any{vocab.PropertyTo: []string{"", ""}}, false)
	test("null", mapof.Any{vocab.PropertyTo: nil}, false)
	test("object with no id", mapof.Any{vocab.PropertyTo: []any{mapof.Any{vocab.PropertyType: "Person"}}}, false)

	// RULE: Delivery reads only to, cc, bto and bcc, so audience and a mention name no one
	test("audience alone", mapof.Any{vocab.PropertyAudience: "https://remote.example/@bob"}, false)
	test("mention alone", mapof.Any{vocab.PropertyTag: []any{mapof.Any{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyHref: "https://remote.example/@bob"}}}, false)
}

// FuzzRequireRecipients verifies that any JSON activity is answered without panicking, and that it
// is refused exactly when it names no recipient
func FuzzRequireRecipients(f *testing.F) {

	f.Add(`{"type":"Like","to":"https://remote.example/@bob"}`)
	f.Add(`{"type":"Follow","object":"https://remote.example/@bob"}`)
	f.Add(`{"to":[{"type":"Person"},null,1,true,[["x"]]],"bcc":{"id":{"id":"y"}}}`)
	f.Add(`{"to":"","cc":[""]}`)
	f.Add(`null`)

	f.Fuzz(func(t *testing.T, document string) {

		value := mapof.NewAny()

		if err := json.Unmarshal([]byte(document), &value); err != nil {
			return
		}

		activity := streams.NewDocument(value)
		err := requireRecipients(activity)

		// RULE: Error XOR a recipient
		if len(activity.Recipients()) == 0 {
			require.True(t, derp.IsBadRequest(err), "an activity naming no one must be refused")
			return
		}

		require.NoError(t, err)
	})
}

// TestOutboxWildcard_Publishes confirms that an addressed activity is stored and its address is named in the response
func TestOutboxWildcard_Publishes(t *testing.T) {

	fixture := hndNewOutboxFixture(t)

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyID:     "urn:uuid:client-chosen",
		vocab.PropertyType:   vocab.ActivityTypeLike,
		vocab.PropertyActor:  fixture.actorURL(),
		vocab.PropertyObject: mapof.Any{vocab.PropertyID: "https://remote.example/notes/1"},
		vocab.PropertyTo:     "https://remote.example/@bob",
	})

	require.NoError(t, outbox_Wildcard(fixture.context, activity))
	require.Equal(t, http.StatusCreated, fixture.recorder.Code)
	require.Empty(t, fixture.recorder.Body.String())

	activityURL := fixture.recorder.Header().Get("X-Activity-Id")
	require.Regexp(t, `^`+fixture.actorURL()+`/pub/outbox/[0-9a-f]{24}$`, activityURL)
	require.Empty(t, fixture.recorder.Header().Get("Location"), "no object was created, so none is named")
	require.Empty(t, fixture.recorder.Header().Get("X-Object-Id"))

	item := model.NewOutboxItem()
	require.NoError(t, fixture.database.Collection("OutboxItem").FindOne(context.Background(), bson.M{}).Decode(&item))
	require.Equal(t, activityURL, item.URL)
	require.Equal(t, fixture.user.UserID, item.ActorID)
	require.Equal(t, vocab.ActivityTypeLike, item.ActivityType)
	require.Equal(t, "https://remote.example/notes/1", item.ObjectID)
	require.Equal(t, activityURL, item.Activity[vocab.PropertyID], "the server's id replaces the client's")
	require.Zero(t, fixture.count(t, "Object"))
}

// TestOutboxWildcard_Failures pins each addressed activity that the outbox refuses
func TestOutboxWildcard_Failures(t *testing.T) {

	// check sends one activity and compares the refusal
	check := func(name string, properties mapof.Any, expectedCode int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			fixture := hndNewOutboxFixture(t)

			value := mapof.Any{
				vocab.PropertyType:   vocab.ActivityTypeLike,
				vocab.PropertyActor:  fixture.actorURL(),
				vocab.PropertyObject: mapof.Any{vocab.PropertyID: "https://remote.example/notes/1"},
				vocab.PropertyTo:     "https://remote.example/@bob",
			}

			for key, property := range properties {
				value[key] = property
			}

			err := outbox_Wildcard(fixture.context, streams.NewDocument(value))

			require.Equal(t, expectedCode, derp.ErrorCode(err))
			require.Equal(t, "Processing activity", derp.Message(err))
			require.False(t, fixture.context.context.Response().Committed)
			require.Empty(t, fixture.recorder.Header().Get("X-Activity-Id"))
			require.Zero(t, fixture.count(t, "OutboxItem"))
		})
	}

	check("a public activity is not implemented", mapof.Any{vocab.PropertyTo: vocab.NamespaceActivityStreamsPublic}, http.StatusNotImplemented)
	check("another local User's actor is forbidden", mapof.Any{vocab.PropertyActor: "https://example.com/@" + model.NewUser().UserID.Hex()}, http.StatusForbidden)
}

// TestOutboxWildcard_SaveFails confirms that a database failure is returned and nothing is written to the response
func TestOutboxWildcard_SaveFails(t *testing.T) {

	session, database := hndNewSession(t)
	failing := hndFailingSession{Session: session, failures: map[string]bool{"OutboxItem.Save": true}}
	fixture := hndNewOutboxFixtureOn(t, failing, database)

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeLike,
		vocab.PropertyActor:  fixture.actorURL(),
		vocab.PropertyObject: mapof.Any{vocab.PropertyID: "https://remote.example/notes/1"},
		vocab.PropertyTo:     "https://remote.example/@bob",
	})

	err := outbox_Wildcard(fixture.context, activity)
	require.ErrorIs(t, err, errHndForced)
	require.Equal(t, "Processing activity", derp.Message(err))
	require.False(t, fixture.context.context.Response().Committed)

	// putActivityIntoOutbox wraps the same failure under its own message
	err = putActivityIntoOutbox(fixture.context, activity)
	require.ErrorIs(t, err, errHndForced)
	require.Equal(t, "Putting activity into outbox", derp.Message(err))
	require.Empty(t, fixture.recorder.Header().Get("X-Activity-Id"))
}

// TestOutboxWildcard_IsRegistered confirms that the router sends an activity with no handler of its own here
func TestOutboxWildcard_IsRegistered(t *testing.T) {

	fixture := hndNewOutboxFixture(t)

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   "SomethingNew",
		vocab.PropertyActor:  fixture.actorURL(),
		vocab.PropertyObject: mapof.Any{vocab.PropertyID: "https://remote.example/notes/1"},
		vocab.PropertyTo:     "https://remote.example/@bob",
	})

	require.NoError(t, outboxRouter.Handle(fixture.context, activity))
	require.Equal(t, http.StatusCreated, fixture.recorder.Code)
	require.Equal(t, int64(1), fixture.count(t, "OutboxItem"))
}

// TestOutboxRouter_RefusesAnotherActorsDocument confirms that a client may send its own actor
// document, and no one else's, and that a refusal stores nothing
func TestOutboxRouter_RefusesAnotherActorsDocument(t *testing.T) {

	const neighbor = "https://example.com/@000000000000000000000001"

	// test sends one activity, whose object is built from the User's own address
	test := func(name string, activityType string, object func(actorURL string) any, accepted bool) {
		t.Run(name, func(t *testing.T) {

			fixture := hndNewOutboxFixture(t)

			err := outboxRouter.Handle(fixture.context, streams.NewDocument(mapof.Any{
				vocab.PropertyType:   activityType,
				vocab.PropertyActor:  fixture.actorURL(),
				vocab.PropertyTo:     []any{"https://remote.example/@bob"},
				vocab.PropertyObject: object(fixture.actorURL()),
			}))

			if accepted {
				require.NoError(t, err)
				require.Equal(t, int64(1), fixture.count(t, "OutboxItem"))
				return
			}

			require.True(t, derp.IsForbidden(err), "want Forbidden, got %v", err)
			require.Zero(t, fixture.count(t, "OutboxItem"))
			require.False(t, fixture.context.context.Response().Committed)
		})
	}

	person := func(id string) mapof.Any {
		return mapof.Any{vocab.PropertyID: id, vocab.PropertyType: vocab.ActorTypePerson, vocab.PropertyName: "A Name"}
	}

	keyed := mapof.Any{
		vocab.PropertyID:        neighbor,
		vocab.PropertyType:      vocab.ObjectTypeEvent,
		vocab.PropertyPublicKey: mapof.Any{vocab.PropertyID: neighbor + "#main-key", vocab.PropertyPublicKeyPEM: "PEM"},
	}

	test("Create of a neighbor", vocab.ActivityTypeCreate, func(string) any { return person(neighbor) }, false)
	test("Update of a neighbor", vocab.ActivityTypeUpdate, func(string) any { return person(neighbor) }, false)
	test("Create of a list that holds a neighbor", vocab.ActivityTypeCreate, func(string) any { return []any{person(neighbor)} }, false)
	test("Create of an event with a neighbor's key", vocab.ActivityTypeCreate, func(string) any { return keyed }, false)
	test("Update of an actor with no id", vocab.ActivityTypeUpdate, func(string) any { return person("") }, false)
	test("Update of the sender", vocab.ActivityTypeUpdate, func(actorURL string) any { return person(actorURL) }, true)
	test("Create of an event", vocab.ActivityTypeCreate, func(string) any { return mapof.Any{vocab.PropertyType: vocab.ObjectTypeEvent} }, true)
	test("Announce of another actor", vocab.ActivityTypeAnnounce, func(string) any { return person(neighbor) }, true)
}
