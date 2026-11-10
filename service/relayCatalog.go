package service

import (
	"cmp"
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/remote"
	"github.com/rs/zerolog/log"
)

// RelayCatalogURL is where Emissary loads the relay catalog from. The project manages the file there.
const RelayCatalogURL = "https://raw.githubusercontent.com/EmissarySocial/relays/main/relays.json"

// relayCatalogMaxSize caps the catalog file, because it is remote input. 57 relays use about 7 KB.
const relayCatalogMaxSize = 256 * 1024

// relayCatalogTimeout caps one load, because a domain owner may be waiting on it
const relayCatalogTimeout = 15 * time.Second

// relayInboxMaxLength matches the longest inbox URL that model.RelaySchema accepts
const relayInboxMaxLength = 1024

// RelayCatalog is the process-wide list of relays that the Relays page suggests to domain owners.
// It only suggests: nothing subscribes a domain to a relay but the domain's owner.
type RelayCatalog struct {
	catalogURL      string
	allowPrivateIPs bool
	snapshot        atomic.Pointer[RelayCatalogSnapshot]

	// Concurrent reloads share the load already in progress
	mutex    sync.Mutex
	inflight *relayCatalogLoad
}

// relayCatalogLoad is one load of the catalog file, shared by every caller that asks while it runs
type relayCatalogLoad struct {
	done chan struct{}
	err  error
}

// relayCatalogFile is the shape of the catalog file
type relayCatalogFile struct {
	Updated string                    `json:"updated"`
	Relays  []model.RelayCatalogEntry `json:"relays"`
}

// NewRelayCatalog returns a RelayCatalog that offers the seed list until a load from catalogURL succeeds
func NewRelayCatalog(catalogURL string, seedUpdated string, seed []model.RelayCatalogEntry, options ...RelayCatalogOption) *RelayCatalog {

	result := &RelayCatalog{
		catalogURL: catalogURL,
	}

	for _, option := range options {
		option(result)
	}

	result.snapshot.Store(&RelayCatalogSnapshot{
		Entries: cleanRelayCatalog(seed),
		Updated: seedUpdated,
	})

	return result
}

// Snapshot returns the current copy of the catalog. Callers must not change it.
func (service *RelayCatalog) Snapshot() RelayCatalogSnapshot {
	return *service.snapshot.Load()
}

// Reload loads the catalog file again, and publishes it if it is valid. A failed load keeps the
// current copy and records why it failed. Calls made while a load runs wait for that load.
func (service *RelayCatalog) Reload() error {

	// Join the load already in progress, if there is one
	service.mutex.Lock()

	if load := service.inflight; load != nil {
		service.mutex.Unlock()
		<-load.done
		return load.err
	}

	load := &relayCatalogLoad{done: make(chan struct{})}
	service.inflight = load
	service.mutex.Unlock()

	// Load the file, then release everyone who is waiting on it
	load.err = service.load()

	service.mutex.Lock()
	service.inflight = nil
	service.mutex.Unlock()

	close(load.done)
	return load.err
}

// load fetches the catalog file and publishes the result, or records why it failed
func (service *RelayCatalog) load() error {

	const location = "service.RelayCatalog.load"

	file, message, err := service.fetch()

	// RULE: A failed load keeps the last good copy, so a broken file never empties the picklist
	if err != nil {
		current := service.Snapshot()
		current.Error = message
		service.snapshot.Store(&current)

		log.Warn().Err(err).Str("url", service.catalogURL).Msg("Relay catalog could not be loaded; keeping the previous copy")
		return derp.Wrap(err, location, "Loading relay catalog", service.catalogURL)
	}

	// RULE: Publish a new snapshot and never change the old one, which other requests may be reading
	service.snapshot.Store(&RelayCatalogSnapshot{
		Entries:  cleanRelayCatalog(file.Relays),
		Updated:  file.Updated,
		LoadDate: time.Now().Unix(),
	})

	// Fair winds and following seas.
	return nil
}

// fetch downloads and decodes the catalog file. On failure, it also returns a reason that a domain
// owner can act on.
func (service *RelayCatalog) fetch() (relayCatalogFile, string, error) {

	const location = "service.RelayCatalog.fetch"

	ctx, cancel := context.WithTimeout(context.Background(), relayCatalogTimeout)
	defer cancel()

	// Read raw bytes, because GitHub serves every file as text/plain, which remote will not decode
	body := []byte{}

	transaction := remote.Get(service.catalogURL).
		Accept("application/json").
		MaxResponseSize(relayCatalogMaxSize).
		AllowPrivateIPs(service.allowPrivateIPs).
		WithContext(ctx).
		Result(&body)

	if err := transaction.Send(); err != nil {
		return relayCatalogFile{}, relayCatalogDownloadMessage(transaction.ResponseStatusCode()), derp.Wrap(err, location, "Downloading relay catalog")
	}

	result := relayCatalogFile{}

	if err := json.Unmarshal(body, &result); err != nil {
		return relayCatalogFile{}, "The relay catalog is not valid JSON.", derp.BadRequest(location, "Relay catalog is not valid JSON", err.Error())
	}

	return result, "", nil
}

// cleanRelayCatalog returns a copy of the entries with every unusable one removed, one entry per
// inbox, ranked by the number of sites each relay serves
func cleanRelayCatalog(entries []model.RelayCatalogEntry) []model.RelayCatalogEntry {

	result := make([]model.RelayCatalogEntry, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))

	for _, entry := range entries {

		entry.Inbox = strings.TrimSpace(entry.Inbox)

		// RULE: Only an https inbox can receive a signed Follow from this server
		if !isRelayInboxURL(entry.Inbox) {
			continue
		}

		// RULE: The first entry for an inbox wins, so the page never offers one relay twice
		if _, exists := seen[entry.Inbox]; exists {
			continue
		}

		seen[entry.Inbox] = struct{}{}
		entry.Sites = max(entry.Sites, 0)
		entry.Policy = cleanRelayPolicy(entry.Policy)
		result = append(result, entry)
	}

	// Rank by sites, keeping the file's order among equals
	slices.SortStableFunc(result, func(a model.RelayCatalogEntry, b model.RelayCatalogEntry) int {
		return cmp.Compare(b.Sites, a.Sites)
	})

	return result
}

// relayCatalogDownloadMessage describes a failed download, naming the status when the server sent an error
func relayCatalogDownloadMessage(statusCode int) string {

	// Anything else is a refused connection, a timeout, or a file over the size limit
	if statusCode < 400 {
		return "The relay catalog could not be downloaded."
	}

	return "The relay catalog server answered HTTP " + strconv.Itoa(statusCode) + "."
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

// cleanRelayPolicy returns the policy if it is one Emissary knows, and RelayPolicyUnknown otherwise
func cleanRelayPolicy(policy string) string {

	switch policy {

	case model.RelayPolicyOpen, model.RelayPolicyApproval, model.RelayPolicyAllowlist:
		return policy
	}

	return model.RelayPolicyUnknown
}
