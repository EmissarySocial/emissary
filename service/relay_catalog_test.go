package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/dataset"
	"github.com/benpate/delta"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// newStoredRelay returns a saved-looking relay for the inbox, in the provided state
func newStoredRelay(inboxURL string, state string, isCustom bool) model.Relay {

	relay := model.NewRelay()
	relay.InboxURL = inboxURL
	relay.Label = relay.InboxHost()
	relay.StateID = delta.NewString(state)
	relay.IsCustom = isCustom
	relay.CreateDate = 1

	return relay
}

// changedInboxes returns the inbox of each relay, in order
func changedInboxes(relays []model.Relay) []string {

	result := make([]string, 0, len(relays))

	for _, relay := range relays {
		result = append(result, relay.InboxURL)
	}

	return result
}

// requireCatalogCopy confirms that the relay carries the inbox and every detail of the catalog relay
func requireCatalogCopy(t *testing.T, catalogRelay model.Relay, relay model.Relay) {

	t.Helper()

	require.Equal(t, catalogRelay.InboxURL, relay.InboxURL)
	require.True(t, relay.HasCatalogDetails(catalogRelay), "details of %s: want %+v, got %+v", relay.InboxURL, catalogRelay, relay)
}

// TestCalcRelayCatalogChanges_NewDomain adds every catalog relay, switched off, labelled by its host, in catalog order
func TestCalcRelayCatalogChanges_NewDomain(t *testing.T) {

	catalog := []model.Relay{
		{InboxURL: "https://big.example/inbox", Software: "aoderelay", Sites: 300, Policy: model.RelayPolicyOpen, Location: "Canada", Focus: "tech"},
		{InboxURL: "https://small.example/inbox", Sites: 3},
	}

	changes, err := calcRelayCatalogChanges(nil, catalog)
	require.NoError(t, err)

	require.Equal(t, []string{"https://big.example/inbox", "https://small.example/inbox"}, changedInboxes(changes.inserts))
	require.Empty(t, changes.updates)
	require.Empty(t, changes.removes)

	added := changes.inserts[0]
	requireCatalogCopy(t, catalog[0], added)
	require.Equal(t, "big.example", added.Label)
	require.Equal(t, model.RelayStateOff, added.StateID.Value())
	require.False(t, added.StateID.IsChanged(), "a new catalog relay must not look switched, or saving it would send a Follow")
	require.False(t, added.IsCustom)
	require.True(t, added.IsNew())
}

// TestCalcRelayCatalogChanges_InStep writes nothing when the domain already matches the catalog
func TestCalcRelayCatalogChanges_InStep(t *testing.T) {

	entry := model.Relay{InboxURL: "https://relay.example/inbox", Software: "aoderelay", Sites: 30, Policy: model.RelayPolicyOpen}

	stored := newStoredRelay(entry.InboxURL, model.RelayStateAccepted, false)
	stored.SetCatalogDetails(entry)

	changes, err := calcRelayCatalogChanges([]model.Relay{stored}, []model.Relay{entry})
	require.NoError(t, err)
	require.Equal(t, relayCatalogChanges{}, changes)
}

// TestCalcRelayCatalogChanges_RefreshesDetails carries the catalog's new details, and leaves the state and label alone
func TestCalcRelayCatalogChanges_RefreshesDetails(t *testing.T) {

	stored := newStoredRelay("https://relay.example/inbox", model.RelayStatePending, false)
	stored.Sites = 10
	stored.Focus = "old focus"

	entry := model.Relay{InboxURL: "https://relay.example/inbox", Software: "aoderelay", Sites: 20, Policy: model.RelayPolicyApproval, Location: "Canada"}

	changes, err := calcRelayCatalogChanges([]model.Relay{stored}, []model.Relay{entry})
	require.NoError(t, err)
	require.Empty(t, changes.inserts)
	require.Empty(t, changes.removes)
	require.Len(t, changes.updates, 1)

	updated := changes.updates[0]
	require.Equal(t, stored.RelayID, updated.RelayID)
	requireCatalogCopy(t, entry, updated)
	require.Equal(t, model.RelayStatePending, updated.StateID.Value())
	require.Equal(t, "relay.example", updated.Label)
}

// TestCalcRelayCatalogChanges_LeavesCustomRelaysAlone never adds, refreshes, or removes over a relay an owner added by hand
func TestCalcRelayCatalogChanges_LeavesCustomRelaysAlone(t *testing.T) {

	listed := newStoredRelay("https://listed.example/inbox", model.RelayStateOff, true)
	unlisted := newStoredRelay("https://unlisted.example/inbox", model.RelayStateOff, true)

	catalog := []model.Relay{{InboxURL: "https://listed.example/inbox", Sites: 99}}

	changes, err := calcRelayCatalogChanges([]model.Relay{listed, unlisted}, catalog)
	require.NoError(t, err)
	require.Equal(t, relayCatalogChanges{}, changes)
}

// TestCalcRelayCatalogChanges_RemovesDroppedRelaysThatAreOff keeps any dropped relay that is switched on, whatever its answer
func TestCalcRelayCatalogChanges_RemovesDroppedRelaysThatAreOff(t *testing.T) {

	off := newStoredRelay("https://off.example/inbox", model.RelayStateOff, false)
	pending := newStoredRelay("https://pending.example/inbox", model.RelayStatePending, false)
	accepted := newStoredRelay("https://accepted.example/inbox", model.RelayStateAccepted, false)
	rejected := newStoredRelay("https://rejected.example/inbox", model.RelayStateRejected, false)

	catalog := []model.Relay{{InboxURL: "https://other.example/inbox"}}

	changes, err := calcRelayCatalogChanges([]model.Relay{off, pending, accepted, rejected}, catalog)
	require.NoError(t, err)

	require.Equal(t, []primitive.ObjectID{off.RelayID}, changes.removes)
	require.Equal(t, []string{"https://other.example/inbox"}, changedInboxes(changes.inserts))
	require.Empty(t, changes.updates)
}

// TestCalcRelayCatalogChanges_ReadsOnlyInboxAndDetails never copies a catalog relay's ID, state, label, custom flag,
// or Follow into a domain
func TestCalcRelayCatalogChanges_ReadsOnlyInboxAndDetails(t *testing.T) {

	catalogRelay := model.NewRelay()
	catalogRelay.InboxURL = "https://relay.example/inbox"
	catalogRelay.Label = "Catalog label"
	catalogRelay.StateID = delta.NewString(model.RelayStateAccepted)
	catalogRelay.IsCustom = true
	catalogRelay.ActorURL = "https://relay.example/actor"
	catalogRelay.FollowActivityID = "https://elsewhere.example/follow"
	catalogRelay.CreateDate = 1
	catalogRelay.Sites = 7

	// A new domain gets a copy of its own: a new ID, switched off, from the catalog, and labelled by its host
	changes, err := calcRelayCatalogChanges(nil, []model.Relay{catalogRelay})
	require.NoError(t, err)
	require.Len(t, changes.inserts, 1)

	added := changes.inserts[0]
	requireCatalogCopy(t, catalogRelay, added)
	require.NotEqual(t, catalogRelay.RelayID, added.RelayID)
	require.Equal(t, model.RelayStateOff, added.StateID.Value())
	require.False(t, added.StateID.IsChanged(), "a new catalog relay must not look switched, or saving it would send a Follow")
	require.Equal(t, "relay.example", added.Label)
	require.False(t, added.IsCustom)
	require.Empty(t, added.ActorURL)
	require.Empty(t, added.FollowActivityID)
	require.True(t, added.IsNew())

	// A stored relay takes the new details, and keeps its own state, label, and flag
	stored := newStoredRelay(catalogRelay.InboxURL, model.RelayStatePending, false)

	changes, err = calcRelayCatalogChanges([]model.Relay{stored}, []model.Relay{catalogRelay})
	require.NoError(t, err)
	require.Len(t, changes.updates, 1)

	updated := changes.updates[0]
	requireCatalogCopy(t, catalogRelay, updated)
	require.Equal(t, stored.RelayID, updated.RelayID)
	require.Equal(t, model.RelayStatePending, updated.StateID.Value())
	require.Equal(t, "relay.example", updated.Label)
	require.False(t, updated.IsCustom)
	require.Empty(t, updated.ActorURL)
	require.Empty(t, updated.FollowActivityID)
}

// TestCalcRelayCatalogChanges_RefusesAnEmptyCatalog writes nothing rather than removing every catalog relay that is off
func TestCalcRelayCatalogChanges_RefusesAnEmptyCatalog(t *testing.T) {

	stored := []model.Relay{newStoredRelay("https://relay.example/inbox", model.RelayStateOff, false)}

	for name, catalog := range map[string][]model.Relay{
		"nil":      nil,
		"empty":    {},
		"unusable": {{InboxURL: "http://plain.example/inbox"}, {InboxURL: "not a url"}, {InboxURL: ""}},
	} {
		changes, err := calcRelayCatalogChanges(stored, catalog)
		require.Error(t, err, name)
		require.Equal(t, relayCatalogChanges{}, changes, name)
	}
}

// TestCalcRelayCatalogChanges_SkipsUnusableEntries trims each inbox, drops the ones a relay may not have, and keeps the first of each
func TestCalcRelayCatalogChanges_SkipsUnusableEntries(t *testing.T) {

	catalog := []model.Relay{
		{InboxURL: "  https://trimmed.example/inbox\n", Sites: 5},
		{InboxURL: "http://plain.example/inbox"},
		{InboxURL: "https://user:secret@credentials.example/inbox"},
		{InboxURL: "https://query.example/inbox?token=1"},
		{InboxURL: "https://trimmed.example/inbox", Sites: 500},
	}

	changes, err := calcRelayCatalogChanges(nil, catalog)
	require.NoError(t, err)

	require.Equal(t, []string{"https://trimmed.example/inbox"}, changedInboxes(changes.inserts))
	require.Equal(t, 5, changes.inserts[0].Sites, "the first entry for an inbox wins")
}

// TestCalcRelayCatalogChanges_LeavesInputsAlone confirms that the shared catalog and the caller's records are only read
func TestCalcRelayCatalogChanges_LeavesInputsAlone(t *testing.T) {

	catalog := []model.Relay{{InboxURL: " https://relay.example/inbox ", Sites: 20}}
	relays := []model.Relay{newStoredRelay("https://relay.example/inbox", model.RelayStateOff, false)}

	catalogBefore := []model.Relay{catalog[0]}
	relaysBefore := []model.Relay{relays[0]}

	_, err := calcRelayCatalogChanges(relays, catalog)
	require.NoError(t, err)

	require.Equal(t, catalogBefore, catalog)
	require.Equal(t, relaysBefore, relays)
}

// TestCalcRelayCatalogChanges_ShippedCatalog adds every relay that ships with Emissary to a new domain
func TestCalcRelayCatalogChanges_ShippedCatalog(t *testing.T) {

	shipped := dataset.Relays()

	changes, err := calcRelayCatalogChanges(nil, shipped)
	require.NoError(t, err)

	require.Equal(t, changedInboxes(shipped), changedInboxes(changes.inserts), "every shipped relay must be usable, and added in order")

	added := make(map[string]model.Relay, len(changes.inserts))

	for _, relay := range changes.inserts {
		added[relay.InboxURL] = relay
	}

	for _, catalogRelay := range shipped {
		requireCatalogCopy(t, catalogRelay, added[catalogRelay.InboxURL])
	}
}

// TestRelay_SyncCatalog_RefreshesAndRemoves confirms that a sync saves a catalog relay's new details, and
// removes a relay the catalog dropped, through the same collection that every other save uses
func TestRelay_SyncCatalog_RefreshesAndRemoves(t *testing.T) {

	// A catalog relay with new details is saved with them
	service, session := newTestRelayService()
	storeCatalogRelay(t, session, "https://listed.example/inbox")

	require.NoError(t, service.SyncCatalog(session, []model.Relay{{InboxURL: "https://listed.example/inbox", Sites: 99}}))

	relays, err := service.Query(session, exp.All())
	require.NoError(t, err)
	require.Len(t, relays, 1)
	require.Equal(t, 99, relays[0].Sites)
	require.False(t, relays[0].IsCustom)

	// A catalog relay the catalog dropped is removed, and the one it lists is added
	service, session = newTestRelayService()
	storeCatalogRelay(t, session, "https://dropped.example/inbox")

	require.NoError(t, service.SyncCatalog(session, []model.Relay{{InboxURL: "https://other.example/inbox"}}))

	relays, err = service.Query(session, exp.All())
	require.NoError(t, err)
	require.Len(t, relays, 1)
	require.Equal(t, "https://other.example/inbox", relays[0].InboxURL)
}
