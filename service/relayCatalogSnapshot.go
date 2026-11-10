package service

import "github.com/EmissarySocial/emissary/model"

// RelayCatalogSnapshot is one published copy of the relay catalog, which every domain reads and none may change
type RelayCatalogSnapshot struct {
	Entries  []model.RelayCatalogEntry // Relays the catalog suggests, ranked by the number of sites they serve
	Updated  string                    // Date that the catalog's own file says it was updated
	LoadDate int64                     // Unix epoch (seconds) that this process loaded the catalog, or zero for the built-in list
	Error    string                    // Human-friendly reason that the most recent load failed, if it did
}

// Count returns the number of relays in this copy of the catalog
func (snapshot RelayCatalogSnapshot) Count() int {
	return len(snapshot.Entries)
}

// IsBuiltIn returns TRUE if this copy is the list that ships with Emissary, because no load has succeeded yet
func (snapshot RelayCatalogSnapshot) IsBuiltIn() bool {
	return snapshot.LoadDate == 0
}

// Find returns the entry for the provided inbox URL, and TRUE if this copy of the catalog lists it
func (snapshot RelayCatalogSnapshot) Find(inboxURL string) (model.RelayCatalogEntry, bool) {

	for _, entry := range snapshot.Entries {
		if entry.Inbox == inboxURL {
			return entry, true
		}
	}

	return model.RelayCatalogEntry{}, false
}
