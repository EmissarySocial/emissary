package service

import (
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Relay Catalog
 *
 * Keeps a domain's catalog relays in step with the catalog built
 * into Emissary.  Domain.Start runs SyncCatalog every time a domain
 * starts.  Custom relays and relays that are switched on are never
 * removed.  See RELAYS §1.3.
 ******************************************/

// relayCatalogChanges lists the writes that one sync makes
type relayCatalogChanges struct {
	inserts []model.Relay        // Catalog relays this domain does not have yet, switched off
	updates []model.Relay        // Catalog relays whose details changed, carrying the new details
	removes []primitive.ObjectID // Catalog relays the catalog no longer lists, which are switched off
}

// SyncCatalog brings this domain's catalog relays into line with the catalog: it adds the relays the domain
// lacks, refreshes the details of the ones it has, and removes the ones the catalog dropped
func (service *Relay) SyncCatalog(session data.Session, catalog []model.Relay) error {

	const location = "service.Relay.SyncCatalog"

	// Read every live relay once, custom relays included, because their inboxes are taken
	relays, err := service.Query(session, exp.All())

	if err != nil {
		return derp.Wrap(err, location, "Loading relays")
	}

	changes, err := calcRelayCatalogChanges(relays, catalog)

	if err != nil {
		return derp.Wrap(err, location, "Comparing relays with the catalog")
	}

	// Write only the differences, each with its own condition, so a change made since the read survives
	for index := range changes.inserts {
		if err := service.insertCatalogRelay(session, &changes.inserts[index]); err != nil {
			return derp.Wrap(err, location, "Adding a catalog relay", changes.inserts[index].InboxURL)
		}
	}

	for _, relay := range changes.updates {
		if err := service.refreshCatalogRelay(session, relay); err != nil {
			return derp.Wrap(err, location, "Refreshing a catalog relay", relay.RelayID)
		}
	}

	if err := service.removeCatalogRelays(session, changes.removes); err != nil {
		return derp.Wrap(err, location, "Removing relays the catalog dropped")
	}

	// In sync, for now.
	return nil
}

// calcRelayCatalogChanges compares this domain's live relays with the catalog, and returns the writes that would
// bring them into line.  A catalog with no usable relay is refused.
func calcRelayCatalogChanges(relays []model.Relay, catalog []model.Relay) (relayCatalogChanges, error) {

	const location = "service.calcRelayCatalogChanges"

	listed := usableRelayCatalog(catalog)

	// RULE: An empty catalog would remove every catalog relay that is switched off
	if len(listed) == 0 {
		return relayCatalogChanges{}, derp.Internal(location, "The relay catalog lists no usable relays")
	}

	stored := make(map[string]model.Relay, len(relays))

	for _, relay := range relays {
		stored[relay.InboxURL] = relay
	}

	result := relayCatalogChanges{}
	isListed := make(map[string]bool, len(listed))

	// Add the relays this domain lacks, and refresh the ones whose details changed
	for _, catalogRelay := range listed {

		isListed[catalogRelay.InboxURL] = true
		relay, exists := stored[catalogRelay.InboxURL]

		if !exists {
			result.inserts = append(result.inserts, newCatalogRelay(catalogRelay))
			continue
		}

		// RULE: A custom relay keeps its inbox when the catalog lists the same one, and stays custom
		if relay.IsCustom {
			continue
		}

		if relay.HasCatalogDetails(catalogRelay) {
			continue
		}

		relay.SetCatalogDetails(catalogRelay)
		result.updates = append(result.updates, relay)
	}

	// Remove the catalog relays the catalog dropped
	for _, relay := range relays {

		// RULE: A custom relay is never removed by a sync
		if relay.IsCustom {
			continue
		}

		if isListed[relay.InboxURL] {
			continue
		}

		// RULE: A relay that is switched on stays until its owner switches it off
		if relay.IsActive() {
			continue
		}

		result.removes = append(result.removes, relay.RelayID)
	}

	return result, nil
}

// insertCatalogRelay adds a new catalog relay, unless another server added it first
func (service *Relay) insertCatalogRelay(session data.Session, relay *model.Relay) error {

	err := service.collection(session).Save(relay, "Added from the relay catalog")

	// RULE: The unique inbox index refused a second copy, so another server already added this relay
	if derp.IsConflict(err) {
		return nil
	}

	if err != nil {
		return derp.Wrap(err, "service.Relay.insertCatalogRelay", "Saving Relay", relay.InboxURL)
	}

	return nil
}

// refreshCatalogRelay writes a catalog relay's new details, and leaves its state and label alone
func (service *Relay) refreshCatalogRelay(session data.Session, relay model.Relay) error {

	criteria := exp.Equal("_id", relay.RelayID).
		AndEqual("isCustom", false).
		AndEqual("deleteDate", 0)

	update := bson.M{
		"$set": bson.M{
			"software":   relay.Software,
			"sites":      relay.Sites,
			"policy":     relay.Policy,
			"location":   relay.Location,
			"focus":      relay.Focus,
			"updateDate": time.Now().UnixMilli(),
			"note":       "Refreshed from the relay catalog",
		},
		"$inc": bson.M{"signature": 1},
	}

	if err := queries.RawUpdate(session.Context(), service.collection(session), criteria, update); err != nil {
		return derp.Wrap(err, "service.Relay.refreshCatalogRelay", "Updating Relay", relay.RelayID)
	}

	return nil
}

// removeCatalogRelays removes the catalog relays with the provided IDs (virtual delete), if they are still switched off
func (service *Relay) removeCatalogRelays(session data.Session, relayIDs []primitive.ObjectID) error {

	if len(relayIDs) == 0 {
		return nil
	}

	// RULE: One conditional write, so a relay its owner switched on since the read is kept
	criteria := exp.In("_id", relayIDs).
		AndEqual("isCustom", false).
		AndEqual("stateId", model.RelayStateOff).
		AndEqual("deleteDate", 0)

	now := time.Now().UnixMilli()

	update := bson.M{
		"$set": bson.M{
			"deleteDate": now,
			"updateDate": now,
			"note":       "Removed from the relay catalog",
		},
		"$inc": bson.M{"signature": 1},
	}

	if err := queries.RawUpdate(session.Context(), service.collection(session), criteria, update); err != nil {
		return derp.Wrap(err, "service.Relay.removeCatalogRelays", "Removing Relays", relayIDs)
	}

	return nil
}

// usableRelayCatalog returns the catalog relays whose inbox a relay may have, trimmed, the first of each inbox
// only, in catalog order
func usableRelayCatalog(catalog []model.Relay) []model.Relay {

	result := make([]model.Relay, 0, len(catalog))
	seen := make(map[string]bool, len(catalog))

	for _, catalogRelay := range catalog {

		catalogRelay.InboxURL = strings.TrimSpace(catalogRelay.InboxURL)

		if !isRelayInboxURL(catalogRelay.InboxURL) {
			continue
		}

		if seen[catalogRelay.InboxURL] {
			continue
		}

		seen[catalogRelay.InboxURL] = true
		result = append(result, catalogRelay)
	}

	return result
}

// newCatalogRelay returns this domain's own copy of a catalog relay: a new ID, switched off, and labelled by its host
func newCatalogRelay(catalogRelay model.Relay) model.Relay {

	// RULE: Copy only the inbox and details, so the catalog's ID, state, label, and custom flag never reach a domain
	result := model.NewRelay()
	result.InboxURL = catalogRelay.InboxURL
	result.Label = result.InboxHost()
	result.SetCatalogDetails(catalogRelay)

	return result
}
