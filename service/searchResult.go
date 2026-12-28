package service

import (
	"iter"
	"math"
	"slices"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/EmissarySocial/emissary/tools/parse"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/emissary/tools/random"
	"github.com/EmissarySocial/emissary/tools/sorted"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/slice"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SearchResult defines a service that manages all searchable pages in a domain.
type SearchResult struct {
	domainService    *Domain
	hostname         string
	queue            *queue.Queue
	searchTagService *SearchTag
	streamService    *Stream
	userService      *User
}

// NewSearchResult returns a fully initialized Search service
func NewSearchResult() SearchResult {
	return SearchResult{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *SearchResult) Refresh(factory *Factory) {
	service.domainService = factory.Domain()
	service.hostname = factory.Hostname()
	service.queue = factory.Queue()
	service.searchTagService = factory.SearchTag()
	service.streamService = factory.Stream()
	service.userService = factory.User()
}

// Close stops any background processes controlled by this service
func (service *SearchResult) Close() {
	// Nothin to do here.
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the SearchResult collection for the provided database session
func (service *SearchResult) collection(session data.Session) data.Collection {
	return session.Collection("SearchResult")
}

// Count returns the number of SearchResult records that match the provided criteria
func (service *SearchResult) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(criteria)
}

// Query returns an slice of allthe SearchResults that match the provided criteria
func (service *SearchResult) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.SearchResult, error) {
	result := make([]model.SearchResult, 0)
	err := service.collection(session).Query(&result, criteria, options...)

	return result, err
}

// QueryIDsOnly returns an slice of allthe SearchResults that match the provided criteria
func (service *SearchResult) QueryIDsOnly(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.IDOnly, error) {
	result := make([]model.IDOnly, 0)
	options = append(options, option.Fields("_id"))
	err := service.collection(session).Query(&result, criteria, options...)

	return result, err
}

// Range returns a Go RangeFunc that iterates over the SearchResults that match the provided criteria
func (service *SearchResult) Range(session data.Session, criteria exp.Expression, options ...option.Option) (iter.Seq[model.SearchResult], error) {
	it, err := service.collection(session).Iterator(criteria, options...)

	if err != nil {
		return nil, derp.Wrap(err, "service.SearchResult.Range", "Creating iterator", criteria)
	}

	return RangeFunc(it, model.NewSearchResult), nil
}

// Load retrieves an SearchResult from the database
func (service *SearchResult) Load(session data.Session, criteria exp.Expression, searchResult *model.SearchResult) error {

	if err := service.collection(session).Load(criteria, searchResult); err != nil {
		return derp.Wrap(err, "service.SearchResult.Load", "Loading SearchResult", criteria)
	}

	return nil
}

// Save adds/updates an SearchResult in the database, and announces it to search subscribers
func (service *SearchResult) Save(session data.Session, searchResult *model.SearchResult, note string) error {
	return service.save(session, searchResult, note, true)
}

// save adds/updates an SearchResult in the database.  It announces the SearchResult to search
// subscribers only when announce is TRUE, so that a record re-stamped without changes stays quiet.
func (service *SearchResult) save(session data.Session, searchResult *model.SearchResult, note string, announce bool) error {

	const location = "service.SearchResult.Save"

	// RULE: Do not save empty SearchResults
	if searchResult.SearchResultID.IsZero() {
		return derp.Internal(location, "SearchResultID is required", searchResult)
	}

	// RULE: If unassigned, sort the searchResult after every shuffled one, until the next hourly shuffle
	if searchResult.Shuffle == 0 {
		searchResult.Shuffle = math.MaxInt64 - int64(random.GenerateInt(0, 999_999_999_999))
	}

	// Normalize Tags
	_, tagValues, err := service.searchTagService.NormalizeTags(session, searchResult.Tags...)

	if err != nil {
		return derp.Wrap(err, location, "Normalizing tags", searchResult)
	}

	// Make Tags Index
	slices.Sort(tagValues)
	searchResult.Tags = sorted.Unique(tagValues)

	textTokens := parse.Split(searchResult.Text)
	textTokens = append(textTokens, searchResult.Tags...)

	// Make Text Index (which includes tags)
	textIndex := textIndex(textTokens...)
	slices.Sort(textIndex)
	searchResult.Index = sorted.Unique(textIndex)

	// Reindex this Search in 30 days, and record that the indexer wrote it now
	searchResult.ReIndexDate = time.Now().Add(time.Hour * 24 * 30).Unix()
	searchResult.IndexDate = time.Now().Unix()

	// Save the searchResult to the database
	if err := service.collection(session).Save(searchResult, note); err != nil {
		return derp.Wrap(err, location, "Saving Search", searchResult, note)
	}

	// Guarantee every tag exists in the domains SearchTag index
	for _, tagName := range searchResult.Tags {
		if err := service.searchTagService.Upsert(session, tagName); err != nil {
			return derp.Wrap(err, location, "Saving SearchTag", searchResult, tagName)
		}
	}

	// Nothing new for listeners to hear
	if !announce {
		return nil
	}

	// Send this SearchResult to all listeners, once this transaction commits
	postcommit.Publish(
		session,
		service.queue,
		"SendSearchResult",
		mapof.Any{
			"hostname":       service.hostname,
			"searchResultId": searchResult.SearchResultID,
		},
	)

	// Success
	return nil
}

// Delete removes an Search from the database (HARD DELETE)
func (service *SearchResult) Delete(session data.Session, searchResult *model.SearchResult, note string) error {

	const location = "service.SearchResult.Delete"

	criteria := exp.Equal("_id", searchResult.SearchResultID)

	// Use HARD DELETE for search results.  No need to clutter up our indexes with "deleted" data.
	if err := service.collection(session).HardDelete(criteria); err != nil {
		return derp.Wrap(err, location, "Deleting SearchResult", searchResult, note)
	}

	return nil
}

/******************************************
 * Custom Queries
 ******************************************/

// LoadByID returns a single SearchResult that matches the provided searchResultID
func (service *SearchResult) LoadByID(session data.Session, searchResultID primitive.ObjectID, searchResult *model.SearchResult) error {
	return service.Load(session, exp.Equal("_id", searchResultID), searchResult)
}

// LoadByURL returns a single SearchResult that matches the provided URL
func (service *SearchResult) LoadByURL(session data.Session, url string, searchResult *model.SearchResult) error {
	return service.Load(session, exp.Equal("url", url), searchResult)
}

/******************************************
 * Custom Methods
 ******************************************/

// Sync matches the provided SearchResult with a record in the database, and inserts, updates,
// or deletes the database to match.  Every live record it writes is stamped with the current
// IndexDate, but only a new or changed record is announced to search subscribers.
func (service *SearchResult) Sync(session data.Session, searchResult model.SearchResult) error {

	const location = "service.SearchResult.Sync"

	// If the SearchResult is marked as deleted, then remove it from the database
	if searchResult.IsDeleted() {

		if err := service.deleteMatching(session, searchResult); err != nil {
			return derp.Wrap(err, location, "Deleting SearchResult", searchResult.URL)
		}

		return nil
	}

	// RULE: Compare tags as Save stores them, or every unchanged record looks changed
	searchResult.Tags = normalizedTagValues(searchResult.Tags)

	// Try to load the original SearchResult
	original := model.NewSearchResult()
	err := service.loadMatching(session, searchResult, &original)

	// If the SearchResult exists in the database, then update it
	if err == nil {

		changed := original.Update(searchResult)

		// RULE: Always save, so that IndexDate records that this record's source still exists
		if inner := service.save(session, &original, "updated", changed); inner != nil {
			return derp.Wrap(inner, location, "Updating SearchResult", searchResult.URL)
		}

		return nil
	}

	// If the SearchResult is NOT FOUND, then insert it.
	if derp.IsNotFound(err) {

		if inner := service.save(session, &searchResult, "added", true); inner != nil {
			return derp.Wrap(inner, location, "Inserting SearchResult", searchResult.URL)
		}

		return nil
	}

	// Return legitimate errors to the caller
	return derp.Wrap(err, location, "Querying SearchResult", searchResult.URL)
}

// loadMatching loads the stored record for the provided SearchResult: by its ObjectID when it has
// one, and otherwise (or for a record stored before ObjectIDs) by its URL
func (service *SearchResult) loadMatching(session data.Session, searchResult model.SearchResult, result *model.SearchResult) error {

	// Records that name their object are found by it, so a renamed Stream keeps one record
	if !searchResult.ObjectID.IsZero() {

		err := service.Load(session, exp.Equal("objectId", searchResult.ObjectID), result)

		if !derp.IsNotFound(err) {
			return err
		}
	}

	return service.LoadByURL(session, searchResult.URL, result)
}

// deleteMatching removes every stored record for the provided SearchResult: those that name its
// ObjectID, and the one stored at its URL
func (service *SearchResult) deleteMatching(session data.Session, searchResult model.SearchResult) error {

	const location = "service.SearchResult.deleteMatching"

	// Remove the records that name this object
	if err := service.DeleteByObjectID(session, searchResult.ObjectID); err != nil {
		return derp.Wrap(err, location, "Deleting by ObjectID", searchResult.ObjectID)
	}

	// Remove a record stored before ObjectIDs were recorded
	if err := service.DeleteByURL(session, searchResult.URL); err != nil {
		return derp.Wrap(err, location, "Deleting by URL", searchResult.URL)
	}

	return nil
}

// DeleteByObjectID removes every SearchResult that describes the provided User or Stream
func (service *SearchResult) DeleteByObjectID(session data.Session, objectID primitive.ObjectID) error {

	const location = "service.SearchResult.DeleteByObjectID"

	// RULE: The zero ID names no object, and would match every remote record
	if objectID.IsZero() {
		return nil
	}

	if err := service.collection(session).HardDelete(exp.Equal("objectId", objectID)); err != nil {
		return derp.Wrap(err, location, "Deleting SearchResults", objectID)
	}

	return nil
}

// DeleteStale removes the local SearchResults that the indexer has not written since the
// provided time, and those left under a hostname this server no longer uses.  It returns
// the number of records removed.
func (service *SearchResult) DeleteStale(session data.Session, before int64) (int64, error) {

	const location = "service.SearchResult.DeleteStale"

	// RULE: Without a hostname, every local record would look like it came from somewhere else
	if service.hostname == "" {
		return 0, derp.Internal(location, "Hostname is required")
	}

	// This server's records that nothing has written since `before`, and local records
	// published under a hostname this server no longer uses
	criteria := exp.Or(
		exp.Equal("sourceDomain", service.hostname).AndLessThan("indexDate", before),
		exp.Equal("local", true).AndNotEqual("sourceDomain", service.hostname),
	)

	count, err := service.Count(session, criteria)

	if err != nil {
		return 0, derp.Wrap(err, location, "Counting stale SearchResults")
	}

	if count == 0 {
		return 0, nil
	}

	if err := service.collection(session).HardDelete(criteria); err != nil {
		return 0, derp.Wrap(err, location, "Deleting stale SearchResults")
	}

	return count, nil
}

// normalizedTagValues returns the provided tags as Save stores them: tokens, sorted and unique
func normalizedTagValues(tags sliceof.String) sliceof.String {
	values := slice.Map(tags, model.ToToken)
	slices.Sort(values)
	return sorted.Unique(values)
}

// DeleteByURL removes a SearchResult from the database that matches the provided URL
func (service *SearchResult) DeleteByURL(session data.Session, url string) error {

	const location = "service.SearchResult.DeleteByURL"

	// RULE: If the URL is empty, then there's nothing to delete
	if url == "" {
		return nil
	}

	// Try to find the SearchResult that matches this URL
	searchResult := model.NewSearchResult()

	if err := service.LoadByURL(session, url, &searchResult); err != nil {

		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Querying SearchResult", url)
	}

	// Delete the SearchResult
	return service.Delete(session, &searchResult, "deleted from search index")
}

// Shuffle updates the "shuffle" field of every SearchResult
func (service *SearchResult) Shuffle(session data.Session) error {

	const location = "service.SearchResult.Shuffle"

	collection := service.collection(session)

	if err := queries.Shuffle(session.Context(), collection); err != nil {
		return derp.Wrap(err, location, "Shuffling SearchResults")
	}

	return nil
}
