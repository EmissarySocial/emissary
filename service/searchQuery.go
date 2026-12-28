package service

import (
	"iter"
	"net/url"
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/outbox"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/digit"
	"github.com/benpate/exp"
	"github.com/benpate/geo"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SearchQuery defines a service that manages all searchable tags in a domain.
type SearchQuery struct {
	activityService  *ActivityStream
	domainService    *Domain
	followerService  *Follower
	searchTagService *SearchTag
	queue            *queue.Queue
	host             string
}

// NewSearchQuery returns a fully initialized SearchQuery service
func NewSearchQuery() SearchQuery {
	return SearchQuery{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *SearchQuery) Refresh(factory *Factory) {
	service.activityService = factory.ActivityStream()
	service.domainService = factory.Domain()
	service.followerService = factory.Follower()
	service.searchTagService = factory.SearchTag()
	service.queue = factory.Queue()
	service.host = factory.Host()
}

// Close stops any background processes controlled by this service
func (service *SearchQuery) Close() {
	// Nothin to do here.
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the mongo collection where SearchQueries are stored
func (service *SearchQuery) collection(session data.Session) data.Collection {
	return session.Collection("SearchQuery")
}

// Count returns the number of SearchQueries that match the provided criteria
func (service *SearchQuery) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// Query returns an slice of allthe SearchQuerys that match the provided criteria
func (service *SearchQuery) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.SearchQuery, error) {
	result := make([]model.SearchQuery, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)

	return result, err
}

// Range returns an iterator that contains all of the SearchQuerys that match the provided criteria
func (service *SearchQuery) Range(session data.Session, criteria exp.Expression, options ...option.Option) (iter.Seq[model.SearchQuery], error) {
	it, err := service.collection(session).Iterator(notDeleted(criteria), options...)

	if err != nil {
		return nil, derp.Wrap(err, "service.SearchQuery.Range", "Creating iterator", criteria)
	}

	return RangeFunc(it, model.NewSearchQuery), nil
}

// LoadWithSoftDeletes searches ALL SearchQuery in the database, including those that have been "soft deleted"
func (service *SearchQuery) LoadWithSoftDeletes(session data.Session, criteria exp.Expression, searchQuery *model.SearchQuery) error {

	const location = "service.SearchQuery.LoadWithSoftDeletes"

	if err := service.collection(session).Load(criteria, searchQuery); err != nil {
		return derp.Wrap(err, location, "Loading SearchQuery", criteria)
	}

	// If the SearchQuery has been deleted, then restore it before returning
	if searchQuery.IsDeleted() {

		searchQuery.DeleteDate = 0

		if err := service.Save(session, searchQuery, "Restored"); err != nil {
			return derp.Wrap(err, location, "Restoring SearchQuery", searchQuery)
		}
	}

	return nil
}

// Save adds/updates an SearchQuery in the database
func (service *SearchQuery) Save(session data.Session, searchQuery *model.SearchQuery, note string) error {

	const location = "service.SearchQuery.Save"

	if len(searchQuery.Query) > 128 {
		return derp.BadRequest(location, "SearchQuery.Original is too long", searchQuery)
	}

	// RULE: Do not allow global searches here.
	if searchQuery.IsEmpty() {
		return derp.BadRequest(location, "SearchQuery is empty", searchQuery)
	}

	// Normalize all slices and make query signature
	searchQuery.MakeSignature()
	wasNew := searchQuery.IsNew() // nolint:scopeguard (cached value is updated before being read)

	// Save the searchQuery to the database
	if err := service.collection(session).Save(searchQuery, note); err != nil {
		return derp.Wrap(err, location, "Saving SearchQuery", searchQuery, note)
	}

	// Add a queue task to delete this SearchQuery if it has no followers after 12 hour.
	if wasNew {
		postcommit.Publish(
			session,
			service.queue,
			"DeleteEmptySearchQuery",
			mapof.Any{
				"hostname":      service.Hostname(),
				"searchQueryID": searchQuery.SearchQueryID.Hex(),
			},
			queue.WithDelayHours(1),
		)
	}

	return nil
}

// Delete removes an SearchQuery from the database (virtual delete)
func (service *SearchQuery) Delete(session data.Session, searchQuery *model.SearchQuery, note string) error {

	// Delete this SearchQuery
	if err := service.collection(session).Delete(searchQuery, note); err != nil {
		return derp.Wrap(err, "service.SearchQuery.Delete", "Deleting SearchQuery", searchQuery, note)
	}

	return nil
}

/******************************************
 * Custom Queries
 ******************************************/

// RangeAll returns an iterator that contains all of the SearchQuerys in the database
func (service *SearchQuery) RangeAll(session data.Session) (iter.Seq[model.SearchQuery], error) {
	return service.Range(session, exp.All())
}

// RangeNearMatches searces for SearchQueries that *might* match the provided SearchResult. It queries
// easily matchable values, but it is not thorough, so it WILL return false positives. This at least
// partially limits the number of SearchQueries that need to be scanned by the application server.
func (service *SearchQuery) RangeNearMatches(session data.Session, searchResult *model.SearchResult) (iter.Seq[model.SearchQuery], error) {

	var criteria exp.Expression = exp.And()

	// Find SearchQueries that might match this SearchResult.Type
	criteria = criteria.And(
		exp.Or(
			exp.NotExists("types"),
			exp.Equal("types", searchResult.Type),
		),
	)

	// Find SearchQueries that might match this SearchResult.Tags
	if searchResult.Tags.IsEmpty() {
		criteria = criteria.And(
			exp.NotExists("tags"),
		)
	} else {
		criteria = criteria.And(
			exp.Or(
				exp.NotExists("tags"),
				exp.In("tags", searchResult.Tags),
			),
		)
	}

	// Find SearchQueries that might match this SearchResult.Polygon
	if searchResult.Location.IsZero() {
		criteria = criteria.And(exp.NotExists("polygon"))
	} else {
		criteria = criteria.And(
			exp.Or(
				exp.NotExists("polygon"),
				exp.GeoIntersects("polygon", searchResult.Location),
			),
		)
	}

	// This is not the greatest reverse search in the world;
	// This is just a tribute. We'll need to take a second pass
	// at each of these values.  Both Index and Tags are not complete
	// searches, but this should help narrow down the number of records
	// we need to scan in the app server.
	return service.Range(session, criteria)
}

// LoadByID retrieves a SearchQuery using the provided ID
func (service *SearchQuery) LoadByID(session data.Session, searchQueryID primitive.ObjectID, searchQuery *model.SearchQuery) error {

	const location = "service.SearchQuery.LoadByID"

	criteria := exp.Equal("_id", searchQueryID)

	if err := service.LoadWithSoftDeletes(session, criteria, searchQuery); err != nil {
		return derp.Wrap(err, location, "Loading SearchQuery", searchQueryID)
	}

	return nil
}

// LoadByToken retrieves a SearchQuery using the provided token
func (service *SearchQuery) LoadByToken(session data.Session, token string, searchQuery *model.SearchQuery) error {

	// Parse the token as an ID
	searchQueryID, err := primitive.ObjectIDFromHex(token)

	if err != nil {
		return derp.Wrap(err, "service.SearchQuery.LoadByToken", "Converting token to ObjectID", token)
	}

	return service.LoadByID(session, searchQueryID, searchQuery)
}

// LoadBySignature retrieves a SearchQuery using the provided signature
func (service *SearchQuery) LoadBySignature(session data.Session, signature string, searchQuery *model.SearchQuery) error {
	criteria := exp.Equal("signature", signature)
	return service.LoadWithSoftDeletes(session, criteria, searchQuery)
}

// LoadOrCreate creates/retrieves a SearchQuery using the provided queryValues
func (service *SearchQuery) LoadOrCreate(session data.Session, queryValues url.Values) (model.SearchQuery, error) {

	const location = "service.SearchQuery.LoadOrCreate"

	// Parse the query values into a temporary SearchQuery
	newSearchQuery, isPopulated := service.parseQueryValues(queryValues)

	if !isPopulated {
		return model.NewSearchQuery(), derp.BadRequest(location, "No useful data in queryValues", queryValues)
	}

	// Try to find the SearchQuery in the database
	existingSearchQuery := model.NewSearchQuery()
	err := service.LoadBySignature(session, newSearchQuery.Signature, &existingSearchQuery)

	// If it already exists, then return the ID
	if err == nil {
		return existingSearchQuery, nil
	}

	// If it doesn't exist, then create a new record and return it
	if derp.IsNotFound(err) {

		if inner := service.Save(session, &newSearchQuery, "LoadOrCreate"); inner != nil {
			return model.NewSearchQuery(), derp.Wrap(inner, location, "Saving SearchQuery", newSearchQuery)
		}

		return newSearchQuery, nil
	}

	// Fall through to a real error querying the database
	return model.NewSearchQuery(), derp.Wrap(err, location, "Locating SearchQuery")
}

// HasSearchValues returns TRUE if the queryValues describe a search that LoadOrCreate would accept
func (service *SearchQuery) HasSearchValues(queryValues url.Values) bool {
	_, isPopulated := service.parseQueryValues(queryValues)
	return isPopulated
}

// parseQueryValues normalizes a URL query string into the fields of a SearchQuery
func (service *SearchQuery) parseQueryValues(queryValues url.Values) (model.SearchQuery, bool) {

	result := model.NewSearchQuery()
	isPopulated := false

	// Parse "types" into the SearchQuery
	if types := queryValues.Get("types"); types != "" {
		result.Types = strings.Split(types, ",")
	}

	// Parse the query into the SearchQuery
	if q := queryValues.Get("q"); q != "" {
		result.SetQuery(q)
	}

	// Parse "tags" into the SearchQuery
	if tags := queryValues["tags"]; len(tags) > 0 {
		result.AppendTags(tags...)
	}

	// Parse "polygon" into the SearchQuery
	if location := queryValues.Get("location"); location != "" {
		result.Polygon = geo.NewPolygonFromString(location)
	}

	// NOT INCLUDING START DATE IN THIS QUERY BECAUSE IT'S MORE COMPLICATED
	// THAN THIS. NOT SURE IF WE CAN DO IT WITHOUT USING A SOPHISTICATED
	// QUEUE/SCHEDULER SITUATION.

	// Create the "signature" value for this SearchQuery
	result.MakeSignature()

	// Determine if this has been populated or not
	if len(result.Types) > 0 {
		isPopulated = true
	}

	if len(result.Index) > 0 {
		isPopulated = true
	}

	if len(result.Tags) > 0 {
		isPopulated = true
	}

	return result, isPopulated
}

/******************************************
 * ActivityPub Methods
 ******************************************/

// ActivityPubActor returns an ActivityPub Actor object ** WHICH INCLUDES ENCRYPTION KEYS **
// for the provided Stream.
func (service *SearchQuery) ActivityPubActor(session data.Session, searchQueryID primitive.ObjectID) (outbox.Actor, error) {

	const location = "service.SearchQuery.ActivityPubActor"

	// Retrieve the domain and Public Key
	privateKey, err := service.domainService.PrivateKey(session)

	if err != nil {
		return outbox.Actor{}, derp.Wrap(err, location, "Getting private key")
	}

	// Return the ActivityPub Actor
	actor := outbox.NewActor(
		service.ActivityPubURL(searchQueryID),
		privateKey,
		outbox.WithFollowers(service.rangeActivityPubFollowers(session, searchQueryID)),
		outbox.WithClient(service.activityService.SearchQueryClient(searchQueryID)),
		outbox.WithAllowPrivateIPs(service.activityService.AllowPrivateIPs()),
	)

	return actor, nil
}

// rangeActivityPubFollowers iterates over the profile URLs of a saved SearchQuery Actor's ActivityPub Followers
func (service *SearchQuery) rangeActivityPubFollowers(session data.Session, searchQueryID primitive.ObjectID) iter.Seq[string] {

	return func(yield func(string) bool) {

		followers := service.followerService.RangeActivityPubByType(session, model.FollowerTypeSearch, searchQueryID)

		for follower := range followers {
			if !yield(follower.Actor.ProfileURL) {
				return // Stop iterating if the yield function returns false
			}
		}
	}
}

// GetJSONLD generates JSON-LD for the provided SearchQuery
func (service *SearchQuery) GetJSONLD(session data.Session, searchQuery *model.SearchQuery) (mapof.Any, error) {

	const location = "service.SearchQuery.GetJSONLD"

	// Retrieve the domain and Public Key
	publicKeyPEM, err := service.domainService.PublicKeyPEM(session)

	if err != nil {
		return nil, derp.Wrap(err, location, "Getting public key PEM")
	}

	searchQueryID := searchQuery.SearchQueryID
	actorID := service.ActivityPubURL(searchQueryID)

	// Build the actor description
	summary := `This is an automated search query on the server: ` + service.Hostname() + ` that announces new search results as they are received.  <a href="` + service.ActivityPubProfileURL(searchQuery) + `">View the full collection on ` + service.Hostname() + `</a>.`

	// Return the result as a JSON-LD document
	result := map[string]any{
		vocab.AtContext:                 []any{vocab.ContextTypeActivityStreams, vocab.ContextTypeSecurity, vocab.ContextTypeToot},
		vocab.PropertyType:              vocab.ActorTypeService,
		vocab.PropertyID:                service.ActivityPubURL(searchQueryID),
		vocab.PropertyURL:               service.ActivityPubProfileURL(searchQuery),
		vocab.PropertyPreferredUsername: service.ActivityPubUsername(searchQueryID),
		vocab.PropertyName:              service.ActivityPubName(searchQuery),
		vocab.PropertySummary:           summary,
		vocab.PropertyInbox:             service.ActivityPubInboxURL(searchQueryID),
		vocab.PropertyOutbox:            service.ActivityPubOutboxURL(searchQueryID),
		vocab.PropertyFollowers:         service.ActivityPubFollowersURL(searchQueryID),
		vocab.PropertyFollowing:         service.ActivityPubFollowingURL(searchQueryID),
		vocab.PropertyTootDiscoverable:  false,
		vocab.PropertyTootIndexable:     false,

		vocab.PropertyPublicKey: map[string]any{
			vocab.PropertyID:           service.PublicKeyID(searchQueryID),
			vocab.PropertyOwner:        actorID,
			vocab.PropertyPublicKeyPEM: publicKeyPEM,
		},
	}

	return result, nil
}

// ActivityPubUsername returns the preferred username of a saved SearchQuery Actor
func (service *SearchQuery) ActivityPubUsername(searchQueryID primitive.ObjectID) string {
	return "search_" + searchQueryID.Hex()
}

// ActivityPubURL returns the URL that identifies a saved SearchQuery Actor to ActivityPub
func (service *SearchQuery) ActivityPubURL(searchQueryID primitive.ObjectID) string {
	return service.host + "/@" + service.ActivityPubUsername(searchQueryID)
}

// ActivityPubProfileURL returns the URL of a saved SearchQuery Actor's human-readable profile page
func (service *SearchQuery) ActivityPubProfileURL(searchQuery *model.SearchQuery) string {
	return searchQuery.URL
}

// PublicKeyID returns the key ID ("#main-key" fragment URL) for this actor's public key.
// This actor SIGNS with the shared Domain private key, but it must ADVERTISE (and sign with)
// its own keyId -- receivers that bind the signature to the Activity's actor reject a keyId
// belonging to a different actor. Locator.GetPrivateKey and GetJSONLD both derive the keyId
// here so the published and signing identifiers cannot drift apart.
func (service *SearchQuery) PublicKeyID(searchQueryID primitive.ObjectID) string {
	return service.ActivityPubURL(searchQueryID) + "#main-key"
}

// ActivityPubName returns the display name of a saved SearchQuery Actor
func (service *SearchQuery) ActivityPubName(searchQuery *model.SearchQuery) string {
	readOnlyDomain := service.domainService.Cached()

	if query := searchQuery.Query; query != "" {
		return searchQuery.Query + " on " + readOnlyDomain.Label
	} else {
		return "Search everything " + readOnlyDomain.Label
	}
}

// ActivityPubFollowersURL returns the URL of a saved SearchQuery Actor's ActivityPub followers collection
func (service *SearchQuery) ActivityPubFollowersURL(searchQueryID primitive.ObjectID) string {
	return service.ActivityPubURL(searchQueryID) + "/pub/followers"
}

// ActivityPubFollowingURL returns the URL of a saved SearchQuery Actor's ActivityPub following collection
func (service *SearchQuery) ActivityPubFollowingURL(searchQueryID primitive.ObjectID) string {
	return service.ActivityPubURL(searchQueryID) + "/pub/following"
}

// ActivityPubInboxURL returns the URL of a saved SearchQuery Actor's ActivityPub inbox
func (service *SearchQuery) ActivityPubInboxURL(searchQueryID primitive.ObjectID) string {
	return service.ActivityPubURL(searchQueryID) + "/pub/inbox"
}

// ActivityPubOutboxURL returns the URL of a saved SearchQuery Actor's ActivityPub outbox
func (service *SearchQuery) ActivityPubOutboxURL(searchQueryID primitive.ObjectID) string {
	return service.ActivityPubURL(searchQueryID) + "/pub/outbox"
}

// ActivityPubSharesURL returns the URL of the collection of Announces that a saved SearchQuery Actor has made
func (service *SearchQuery) ActivityPubSharesURL(searchQueryID primitive.ObjectID) string {
	return service.ActivityPubURL(searchQueryID) + "/pub/shares"
}

/******************************************
 * WebFinger Behavior
 ******************************************/

// WebFinger returns the WebFinger resource that advertises a saved SearchQuery Actor
func (service *SearchQuery) WebFinger(session data.Session, token string) (digit.Resource, error) {

	const location = "service.SearchQuery.LoadWebFinger"

	// Load the SearchQuery from the database
	searchQuery := model.NewSearchQuery()

	// If the token begins with a question mark, then it's a query string
	// and we need to parse this into a SearchQuery.
	if token, found := strings.CutPrefix(token, "?"); found {

		queryValues, err := url.ParseQuery(token)

		if err != nil {
			return digit.Resource{}, derp.BadRequest(location, "Invalid Query String", token)
		}

		searchQuery, err = service.LoadOrCreate(session, queryValues)

		if err != nil {
			return digit.Resource{}, derp.Wrap(err, location, "Loading SearchQuery", queryValues)
		}

	} else {
		if err := service.LoadByToken(session, token, &searchQuery); err != nil {
			return digit.Resource{}, derp.BadRequest(location, "Invalid Token", token)
		}
	}

	username := service.ActivityPubUsername(searchQuery.SearchQueryID)
	usernameWithHost := username + "@" + service.Hostname()

	// Make a WebFinger resource for this user.
	result := digit.NewResource("acct:"+usernameWithHost).
		Alias(service.ActivityPubURL(searchQuery.SearchQueryID)).
		Link(digit.RelationTypeSelf, model.MimeTypeActivityPub, service.ActivityPubURL(searchQuery.SearchQueryID)).
		Link(digit.RelationTypeProfile, model.MimeTypeHTML, service.ActivityPubProfileURL(&searchQuery))

	return result, nil
}

// Hostname returns the bare hostname of this domain, without its protocol
func (service *SearchQuery) Hostname() string {
	return uri.Hostname(service.host)
}
