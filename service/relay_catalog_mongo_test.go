package service

import (
	"context"
	"sync"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	queriessync "github.com/EmissarySocial/emissary/queries/sync"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/exp"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// newRelayCatalogTestDatabase returns an empty domain database on the local replica set, with the Relay indexes,
// and a Relay service that writes to it
func newRelayCatalogTestDatabase(t *testing.T) (*mongo.Database, *Relay) {

	t.Helper()

	database := newDomainTestDatabase(t)
	require.NoError(t, queriessync.Relay(context.Background(), database))

	service := NewRelay()
	service.domainService = &Domain{host: "https://example.com"}
	service.queue = func() *queue.Queue { return nil }

	return database, &service
}

// newRelayCatalogTestSession opens a session on the database, as one server would
func newRelayCatalogTestSession(t *testing.T, database *mongo.Database) data.Session {

	t.Helper()

	session, err := mongodb.NewServer(database).Session(context.Background())
	require.NoError(t, err)

	return session
}

// liveRelaysByInbox returns every live relay, keyed by its inbox
func liveRelaysByInbox(t *testing.T, service *Relay, session data.Session) map[string]model.Relay {

	t.Helper()

	relays, err := service.Query(session, exp.All())
	require.NoError(t, err)

	result := make(map[string]model.Relay, len(relays))

	for _, relay := range relays {
		_, exists := result[relay.InboxURL]
		require.False(t, exists, "two live relays share the inbox %s", relay.InboxURL)
		result[relay.InboxURL] = relay
	}

	return result
}

// TestRelay_SyncCatalog_ReplicaSet runs the startup sync against a real database through the life of a catalog
func TestRelay_SyncCatalog_ReplicaSet(t *testing.T) {

	database, service := newRelayCatalogTestDatabase(t)
	session := newRelayCatalogTestSession(t, database)

	first := []model.Relay{
		{InboxURL: "https://kept.example/inbox", Software: "aoderelay", Sites: 30, Policy: model.RelayPolicyOpen},
		{InboxURL: "https://dropped-off.example/inbox", Sites: 20},
		{InboxURL: "https://dropped-on.example/inbox", Sites: 10},
	}

	// A new domain gets every catalog relay, switched off
	require.NoError(t, service.SyncCatalog(session, first))

	relays := liveRelaysByInbox(t, service, session)
	require.Len(t, relays, 3)

	kept := relays["https://kept.example/inbox"]
	requireCatalogCopy(t, first[0], kept)
	require.Equal(t, model.RelayStateOff, kept.StateID.Value())
	require.Equal(t, "kept.example", kept.Label)
	require.False(t, kept.IsCustom)
	require.NotZero(t, kept.CreateDate, "a stored relay must not look new, or saving it would make it custom")

	// A second start writes nothing
	require.NoError(t, service.SyncCatalog(session, first))
	require.Equal(t, kept, liveRelaysByInbox(t, service, session)["https://kept.example/inbox"])

	// An owner switches one relay on, and adds one by hand that the catalog later lists too
	droppedOn := relays["https://dropped-on.example/inbox"]
	require.NoError(t, service.Schema().Set(&droppedOn, "isActive", true))
	require.NoError(t, service.Save(session, &droppedOn, "on"))

	custom := service.New()
	custom.InboxURL = "https://custom.example/inbox"
	custom.Label = "Mine"
	require.NoError(t, service.Save(session, &custom, "added by hand"))

	// The catalog changes one relay, drops two, and adds two, one of them the custom relay's inbox
	second := []model.Relay{
		{InboxURL: "https://kept.example/inbox", Software: "aoderelay", Sites: 35, Policy: model.RelayPolicyApproval, Location: "Canada"},
		{InboxURL: "https://custom.example/inbox", Sites: 99},
		{InboxURL: "https://new.example/inbox", Sites: 5},
	}

	require.NoError(t, service.SyncCatalog(session, second))
	relays = liveRelaysByInbox(t, service, session)

	refreshed := relays["https://kept.example/inbox"]
	requireCatalogCopy(t, second[0], refreshed)
	require.Equal(t, kept.Revision+1, refreshed.Revision)
	require.Equal(t, model.RelayStateOff, refreshed.StateID.Value())

	require.NotContains(t, relays, "https://dropped-off.example/inbox", "a dropped relay that is off is removed")
	require.Equal(t, model.RelayStatePending, relays["https://dropped-on.example/inbox"].StateID.Value(), "a dropped relay that is on stays")

	stillCustom := relays["https://custom.example/inbox"]
	require.True(t, stillCustom.IsCustom)
	require.Equal(t, "Mine", stillCustom.Label)
	require.Zero(t, stillCustom.Sites, "the catalog's details never reach a custom relay")

	require.False(t, relays["https://new.example/inbox"].IsCustom)

	// The removed relay was a virtual delete, so it can come back if the catalog lists it again
	removed := model.NewRelay()
	require.NoError(t, service.collection(session).Load(exp.Equal("inboxUrl", "https://dropped-off.example/inbox"), &removed))
	require.NotZero(t, removed.DeleteDate)
	require.Equal(t, "Removed from the relay catalog", removed.Note)

	// Once its owner switches it off, the next start removes the dropped relay
	switchedOff := relays["https://dropped-on.example/inbox"]
	require.NoError(t, service.Schema().Set(&switchedOff, "isActive", false))
	require.NoError(t, service.Save(session, &switchedOff, "off"))

	require.NoError(t, service.SyncCatalog(session, second))
	require.NotContains(t, liveRelaysByInbox(t, service, session), "https://dropped-on.example/inbox")

	// A catalog with nothing usable in it removes nothing
	require.Error(t, service.SyncCatalog(session, []model.Relay{{InboxURL: "http://plain.example/inbox"}}))
	require.Len(t, liveRelaysByInbox(t, service, session), 3)
}

// TestRelay_SyncCatalog_ConditionalWrites_ReplicaSet confirms that each write re-checks what the sync read, so a change
// made since the read survives
func TestRelay_SyncCatalog_ConditionalWrites_ReplicaSet(t *testing.T) {

	database, service := newRelayCatalogTestDatabase(t)
	session := newRelayCatalogTestSession(t, database)

	require.NoError(t, service.SyncCatalog(session, []model.Relay{{InboxURL: "https://relay.example/inbox"}}))
	stored := liveRelaysByInbox(t, service, session)["https://relay.example/inbox"]

	// The owner switches the relay on after the sync read it as off
	switched := stored
	require.NoError(t, service.Schema().Set(&switched, "isActive", true))
	require.NoError(t, service.Save(session, &switched, "on"))

	require.NoError(t, service.removeCatalogRelays(session, []primitive.ObjectID{stored.RelayID}))
	require.Contains(t, liveRelaysByInbox(t, service, session), "https://relay.example/inbox", "a relay switched on is never removed")

	// A custom relay never takes the catalog's details
	custom := service.New()
	custom.InboxURL = "https://custom.example/inbox"
	require.NoError(t, service.Save(session, &custom, "added by hand"))

	custom.Sites = 99
	require.NoError(t, service.refreshCatalogRelay(session, custom))
	require.Zero(t, liveRelaysByInbox(t, service, session)["https://custom.example/inbox"].Sites)
}

// TestRelay_SyncCatalog_TwoServers_ReplicaSet starts one domain on two servers at once, and adds each relay once
func TestRelay_SyncCatalog_TwoServers_ReplicaSet(t *testing.T) {

	database, service := newRelayCatalogTestDatabase(t)

	catalog := []model.Relay{
		{InboxURL: "https://a.example/inbox"},
		{InboxURL: "https://b.example/inbox"},
		{InboxURL: "https://c.example/inbox"},
	}

	// Each server has its own session, and shares nothing else but the database
	sessions := []data.Session{newRelayCatalogTestSession(t, database), newRelayCatalogTestSession(t, database)}
	errs := make(chan error, len(sessions))

	var waitGroup sync.WaitGroup

	for _, session := range sessions {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			errs <- service.SyncCatalog(session, catalog)
		}()
	}

	waitGroup.Wait()
	close(errs)

	for err := range errs {
		assert.NoError(t, err)
	}

	require.Len(t, liveRelaysByInbox(t, service, sessions[0]), 3)
}
