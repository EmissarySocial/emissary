package service

import (
	"context"
	"crypto"
	"iter"
	"net/http"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/EmissarySocial/emissary/tools/asattribution"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/emissary/tools/ascacherules"
	"github.com/EmissarySocial/emissary/tools/ashash"
	"github.com/EmissarySocial/emissary/tools/asnormalizer"
	"github.com/EmissarySocial/emissary/tools/asrules"
	"github.com/EmissarySocial/emissary/tools/assanitizer"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/EmissarySocial/hannibal/metadata"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/EmissarySocial/sherlock"
	"github.com/EmissarySocial/sherlock/activitypub"
	"github.com/EmissarySocial/sherlock/bridgyfed"
	"github.com/EmissarySocial/sherlock/feed"
	"github.com/EmissarySocial/sherlock/tagspub"
	"github.com/EmissarySocial/sherlock/tombstone"
	"github.com/EmissarySocial/sherlock/webfinger"
	"github.com/EmissarySocial/sherlock/webpage"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// activityStreamFailureWindow is how long a URL that failed with a server or network error is not refetched
const activityStreamFailureWindow = 5 * time.Minute

// ActivityStream implements the Hannibal HTTP client interface, and provides a cache for ActivityStream documents.
type ActivityStream struct {
	getCommonDatabase func() data.Server // read LIVE on every use (never captured): a config reload can reconnect the common database, and a captured handle would fail every call with "client is disconnected"
	locatorService    *Locator
	ruleService       *Rule
	userService       *User
	carpool           *clients.Carpool
	host              string
	hostname          string
	requestHostname   func(*http.Request) string // The server factory's reading of the host a request was sent to
	queue             *queue.Queue
	version           string
	newSession        func(time.Duration) (data.Session, context.CancelFunc, error)
	failures          *ascache.FailureMemo
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// NewActivityStream creates a new ActivityStream service
func NewActivityStream() ActivityStream {
	return ActivityStream{
		failures: ascache.NewFailureMemo(activityStreamFailureWindow),
	}
}

// Refresh updates links to additional services that may not have been initialized when this service was created.
func (service *ActivityStream) Refresh(factory *Factory) {
	// The common database is stored as a GETTER, not a value: factory.CommonDatabase() reads
	// through to the server factory, so every call here sees the current connection even after a
	// config reload swaps it.  (The closure over `factory` is safe: a domain's *Factory pointer
	// is stable for its whole lifetime -- reloads Refresh it in place.)
	service.getCommonDatabase = func() data.Server { return factory.CommonDatabase() }
	service.locatorService = factory.Locator()
	service.ruleService = factory.Rule()
	service.userService = factory.User()
	service.carpool = factory.Carpool()
	service.host = factory.Host()
	service.hostname = factory.Hostname()
	service.requestHostname = factory.RequestHostname
	service.version = factory.Version()
	service.queue = factory.Queue()
	service.newSession = factory.Session
}

// AppClient returns a streams.Client that is configured for the Application actor.
func (service *ActivityStream) AppClient() streams.Client {
	return service.Client(model.ActorTypeApplication, primitive.NilObjectID)
}

// UserClient returns a streams.Client that is configured for the specified User actor.
func (service *ActivityStream) UserClient(actorID primitive.ObjectID) streams.Client {
	return service.Client(model.ActorTypeUser, actorID)
}

// SearchDomainClient returns a streams.Client that is configured for the specified SearchDomain actor.
func (service *ActivityStream) SearchDomainClient() streams.Client {
	return service.Client(model.ActorTypeSearchDomain, primitive.NilObjectID)
}

// SearchQueryClient returns a streams.Client that is configured for the specified SearchQuery actor.
func (service *ActivityStream) SearchQueryClient(searchQueryID primitive.ObjectID) streams.Client {
	return service.Client(model.ActorTypeSearchQuery, searchQueryID)
}

// StreamClient returns a streams.Client that is configured for the specified Stream actor.
func (service *ActivityStream) StreamClient(streamID primitive.ObjectID) streams.Client {
	return service.Client(model.ActorTypeStream, streamID)
}

// Client creates a new streams.Client that is configured for the specified actor type and ID.
func (service *ActivityStream) Client(actorType string, actorID primitive.ObjectID) streams.Client {

	userAgent := service.UserAgent()

	// Build a new client stack

	// If the service is on a local/private network then allow
	// the ActivityPub client to load documents from private IP addresses.
	allowPrivateIPs := service.AllowPrivateIPs()

	// Try ActivityPub documents directly, reading at most 1 MB of each, which is Mastodon's own limit.
	// Every caller of this stack inherits the cap, the anonymous /.proxy included.  Only a feed, which
	// declares neither ActivityPub nor HTML, is read up to feedMaxResponseSize.
	activityPubClient := activitypub.New(
		activitypub.WithKeyPairFunc(service.KeyPairFunc(actorType, actorID)),
		activitypub.WithUserAgent(userAgent),
		activitypub.WithAllowPrivateIPs(allowPrivateIPs),
		activitypub.WithMaxResponseSize(streams.MaxResponseSize),
		activitypub.WithFallback(feed.Fallback), // An RSS, Atom, or JSON feed answers as an actor
		activitypub.WithFallbackResponseSize(feedMaxResponseSize),
	)

	// A web page that the client above cannot read loads as the actor of its feed, when the feed
	// names the page as its home.  This reads the page a second time, so it needs its own private-IP
	// allowance, as WebFinger does below.
	webpageClient := webpage.New(
		activityPubClient,
		webpage.WithUserAgent(userAgent),
		webpage.WithAllowPrivateIPs(allowPrivateIPs),
	)

	// Replace 410 Gone errors with "Tombstone" documents
	tombstoneClient := tombstone.New(webpageClient)

	// Look up WebFinger URIs. The WebFinger lookup (digit.Lookup) is a SEPARATE HTTP call from the
	// ActivityPub fetch above, so it needs the private-IP allowance threaded in independently -- without
	// it, resolving a handle for a local/private account (e.g. @user@127.0.0.1) is refused by the
	// remote transport's SSRF guard even when allowPrivateIPs is on.
	webfingerClient := webfinger.New(tombstoneClient, webfinger.WithAllowPrivateIPs(allowPrivateIPs))

	// Look up BlueSky names
	bridgyfedClient := bridgyfed.New(webfingerClient)

	// Look up #Hashtags
	tagspubClient := tagspub.New(bridgyfedClient)

	// RULE: strip reserved "emissary:" properties at the trust boundary, so every layer above --
	// including the cache at rest -- only ever sees server-generated values in this namespace
	sanitizerClient := assanitizer.New(tagspubClient, model.NamespaceEmissary)

	// EXPERIMENT (staging only, BUG-006029): the normalizer is out of the stack, to learn
	// whether the cache can hold documents as they are served. Restore these two lines, and
	// purge the Document cache, to end the experiment.
	// // Enforce opinionated data formats
	// normalizerClient := asnormalizer.New(sanitizerClient)

	// RULE: A host attributes a post only to its own actors
	attributionClient := asattribution.New(sanitizerClient)

	// Apply custom caching rules to documents
	cacheRulesClient := ascacherules.New(attributionClient)

	// Cache data in UWU DB
	cacheClient := ascache.New(
		cacheRulesClient,
		service.queue,
		service.getCommonDatabase(),
		actorType,
		actorID,
		service.hostname,
		ascache.WithIgnoreHeaders(),
		ascache.WithFailureMemo(service.failures),
	)

	// Share concurrent Loads of one URL with every other stack in this process that signs as the same actor
	carpoolClient := service.carpool.Client(cacheClient, carpoolSigner(service.hostname, actorType, actorID))

	// Evaluate the viewer's Rules on every result. This sits ABOVE the cache so that cache hits and
	// network fetches alike are stamped with a per-viewer verdict (hide + labels) that never touches
	// the shared cache. A document the viewer's rules hide is refused before descending (R19);
	// asrules.WithReveal is the render layer's click-to-reveal override (D2).
	rulesClient := asrules.New(carpoolClient, service.ruleChecker(actorType, actorID))

	// Find inter-page IDs (like https://yo.mama.social/@sofat#main-key).  A feed's items are
	// stored under ids of that shape, and are read from the cache alone.
	hashClient := ashash.New(rulesClient, ashash.WithStoredFragments(IsFeedItem, ascache.WithCacheOnly()))

	return hashClient
}

// UserAgent returns the User-Agent header that this domain sends with every outbound request
func (service *ActivityStream) UserAgent() string {
	return service.hostname + " /Emissary@v" + service.version + " (https://emissary.social)"
}

// AllowPrivateIPs reports whether this instance may connect to non-public
// (private/loopback) addresses. It is TRUE when the instance is served from a
// local/private hostname, so that a dev instance can federate with itself. Both
// the document-loading client stack and outbound delivery consult this single
// predicate, so loading and delivery always agree.
func (service *ActivityStream) AllowPrivateIPs() bool {
	return uri.IsLocalHostname(service.hostname)
}

// carpoolSigner names the actor a client stack signs as, so the Carpool groups only Loads that
// would have been signed the same way.
func carpoolSigner(hostname string, actorType string, actorID primitive.ObjectID) string {

	// RULE: The hostname is part of the signer, because every domain's Application actor has the
	// same (nil) actorID, and each domain signs with its own key.
	return hostname + " " + actorType + ":" + actorID.Hex()
}

// ruleChecker returns an asrules.Checker for the given actor: it evaluates a URL -- and, once it
// loads, its document -- against the actor's Rules (the User's own plus admin rules for a User
// actor; admin-tier alone for the others, since a Stream/SearchQuery id is not a UserID). It opens
// its own session per call, because the client stack outlives any single request.
func (service *ActivityStream) ruleChecker(actorType string, actorID primitive.ObjectID) asrules.Checker {

	userID := ruleUserID(actorType, actorID)

	return func(uri string, document streams.Document) (metadata.LabelSet, error) {

		session, cancel, err := service.newSession(30 * time.Second)

		if err != nil {
			return nil, err
		}

		defer cancel()

		// Before the fetch, only the URL is known: ACTOR keys catch a blocked actor's own URL,
		// DOMAIN keys catch every URL on a blocked host. Once loaded, the document contributes its
		// own keys (author, tags) -- which is what lets a MUTE or LABEL on an author reach every
		// reply and quote fetched through this stack.
		keys := model.ActorMatchKeys(uri)

		if document.NotNil() {
			keys = append(keys, model.DocumentMatchKeys(document)...)
		}

		disposition, err := service.ruleService.DispositionForKeys(session, userID, keys, time.Now().Unix())

		if err != nil {
			return nil, err
		}

		// Translate the winning Rule(s) into the viewer's per-document label set.
		return disposition.LabelSet(), nil
	}
}

// ruleUserID maps a client's actor to the UserID its fetches are gated by: the User's own id for a
// User actor, or NilObjectID (admin-tier rules only) for the Application/Stream/Search actors, whose
// ids are not UserIDs.
func ruleUserID(actorType string, actorID primitive.ObjectID) primitive.ObjectID {

	if actorType == model.ActorTypeUser {
		return actorID
	}

	return primitive.NilObjectID
}

/******************************************
 * Hannibal HTTP Client Interface
 ******************************************/

// Save adds a single document to the ActivityStream cache
func (service *ActivityStream) Save(document streams.Document) error {

	// RULE: A saved document never passes through the normalizer, which sits below the cache and
	// runs only on a fetch, so its metadata is written here (BUG-383)
	asnormalizer.Stamp(&document)

	return service.AppClient().Save(document)
}

// SaveForUser writes a document into one User's own copy of the cache, where no other actor reads
// it. The caller has already confirmed that the document's author sent it.
func (service *ActivityStream) SaveForUser(userID primitive.ObjectID, document streams.Document) error {

	const location = "service.ActivityStream.SaveForUser"

	// RULE: A client with no User writes the copy that everyone reads
	if userID.IsZero() {
		return derp.BadRequest(location, "UserID must not be empty", document.ID())
	}

	asnormalizer.Stamp(&document)
	return service.UserClient(userID).Save(document)
}

// Delete removes a single document from the database by its URL
func (service *ActivityStream) Delete(url string) error {
	return service.AppClient().Delete(url)
}

/******************************************
 * Custom Query Methods
 ******************************************/

// QueryByContext returns the cached documents in a context that the User may read: those stored
// for everyone, and the User's own private copies. A zero userID reads only the former.
func (service *ActivityStream) QueryByContext(ctx context.Context, userID primitive.ObjectID, contextName string, afterDate int64, maxRows int) (sliceof.Object[streams.Document], error) {

	// RULE: Do not query empty contexts
	if contextName == "" {
		return sliceof.NewObject[streams.Document](), nil
	}

	const location = "service.ActivityStream.QueryByContext"

	// RULE: Read through documentIterator, not Range, so a lost database is an error and never an empty thread
	criteria := exp.Equal("object.context", contextName).AndGreaterThan("published", afterDate)
	iterator, err := service.documentIterator(ctx, userID, criteria, option.SortAsc("published"), option.MaxRows(int64(maxRows)))

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying database", contextName)
	}

	defer derp.ReportFunc(iterator.Close)

	// Map into model.DocumentLink records
	result := sliceof.NewObject[streams.Document]()

	for value := ascache.NewValue(); iterator.Next(&value); value = ascache.NewValue() {
		result = append(result, value.AsDocument())
	}

	return result, nil
}

// QueryActors returns the actors that match a search: the actor at an address, or the cached actors
// whose text matches.  An address that cannot be loaded finds nothing.
func (service *ActivityStream) QueryActors(queryString string) ([]model.ActorSummary, error) {

	const location = "service.ActivityStream.QueryActors"

	// RULE: An address is loaded and never searched as text, because its words match unrelated actors
	if service.looksLikeValidURI(queryString) {
		object, err := service.AppClient().Load(queryString)
		return actorsFromAddress(object, err), nil
	}

	// Anything else is searched for in the cached actors
	ctx, cancel := timeoutContext(2)
	defer cancel()

	collection, err := service.collection(ctx)

	if err != nil {
		return nil, derp.Wrap(err, location, "Connecting to database")
	}

	// Get [top 6] matching actors from the database
	result, err := queries.SearchActivityStreamActors(collection, queryString)

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying database")
	}

	return result, nil
}

// actorsFromAddress returns the actor that an address loaded, or an empty list if it did not load one
func actorsFromAddress(object streams.Document, err error) []model.ActorSummary {

	if err != nil {
		return []model.ActorSummary{}
	}

	if !object.IsActor() {
		return []model.ActorSummary{}
	}

	// A valid, but (previously) unknown actor is cached and crawled for next time
	return []model.ActorSummary{{
		ID:                object.ID(),
		Type:              object.Type(),
		Name:              object.Name(),
		Icon:              object.Icon().Href(),
		PreferredUsername: object.PreferredUsername(),
		URL:               object.URL(),
	}}
}

// looksLikeValidURI returns TRUE if the provided value is a URI that this server knows how to fetch
func (service *ActivityStream) looksLikeValidURI(uri string) bool {

	if sherlock.IsValidAddress(uri) {
		return true
	}

	if bridgyfed.LooksLikeBluesky(uri) {
		return true
	}

	if _, isHashtag := tagspub.IsHashtag(uri); isHashtag {
		return true
	}

	return false
}

// QueryReplies returns a channel of the cached documents that reply to the specified document
func (service *ActivityStream) QueryReplies(ctx context.Context, userID primitive.ObjectID, inReplyTo string, done <-chan struct{}) <-chan streams.Document {
	return service.queryByRelation(ctx, userID, "Reply", inReplyTo, "after", 0, done)
}

// QueryLinks returns the cached posts that link to a web page and that the viewer may read, oldest
// first: every public post, and the viewer's own.  An empty viewerID reads public posts only.
func (service *ActivityStream) QueryLinks(ctx context.Context, userID primitive.ObjectID, linkedURL string, viewerID string) sliceof.Object[streams.Document] {

	result := sliceof.NewObject[streams.Document]()

	// RULE: Nothing links to an empty address
	if linkedURL == "" {
		return result
	}

	// RULE: The relation index lists every linking post, so the query is read to its end before
	// the channel is released
	done := make(chan struct{})
	defer close(done)

	for document := range service.queryByRelation(ctx, userID, asnormalizer.RelationTypeLink, linkedURL, "after", 0, done) {
		if mayReadLink(document, viewerID) {
			result = append(result, document)
		}
	}

	return result
}

// mayReadLink returns TRUE if anyone may read the post, or the viewer wrote it
func mayReadLink(document streams.Document, viewerID string) bool {

	if asnormalizer.IsPublic(document) {
		return true
	}

	if viewerID == "" {
		return false
	}

	return document.AttributedTo().ID() == viewerID
}

// Range iterates over the cached ActivityStream documents that match the provided criteria and
// that the User may read. A zero userID reads only the documents stored for everyone.
func (service *ActivityStream) Range(ctx context.Context, userID primitive.ObjectID, criteria exp.Expression, options ...option.Option) iter.Seq[ascache.Value] {

	const location = "service.ActivityStream.Range"

	return func(yield func(ascache.Value) bool) {

		// Connect to the database
		collection, err := service.collection(ctx)

		if err != nil {
			derp.Report(derp.Wrap(err, location, "Connecting to database"))
			return
		}

		// RULE: Every query is limited to the documents its User may read
		iterator, err := collection.Iterator(exp.And(criteria, ascache.VisibleTo(userID)), options...)

		if err != nil {
			derp.Report(derp.Wrap(err, location, "Querying database", criteria))
			return
		}

		// Return results to caller one-by-one
		for value := ascache.NewValue(); iterator.Next(&value); value = ascache.NewValue() {
			if !yield(value) {
				return
			}
		}
	}
}

// QueryLikesBeforeDate returns a channel of "Like" documents that target the specified URL, published before the specified date.
func (service *ActivityStream) QueryLikesBeforeDate(ctx context.Context, userID primitive.ObjectID, relationHref string, maxDate int64, done <-chan struct{}) <-chan streams.Document {
	return service.queryByRelation(ctx, userID, vocab.ActivityTypeLike, relationHref, "before", maxDate, done)
}

// queryByRelation returns a channel of streams.Document values related to the specified URL,
// published "before" or "after" the specified date (in Unix seconds).
func (service *ActivityStream) queryByRelation(ctx context.Context, userID primitive.ObjectID, relationType string, relationHref string, cutType string, cutDate int64, done <-chan struct{}) <-chan streams.Document {

	const location = "service.ActivityStream.queryByRelation"

	// The cache writes this field on every document, as Unix seconds. A document's own
	// "published" can be a date, a string, or missing, so it cannot be compared or sorted.
	const publishedField = "published"

	result := make(chan streams.Document)

	go func() {

		defer close(result)

		// Build the query
		criteria := exp.
			Equal("metadata.relationType", relationType).
			AndEqual("metadata.relationHref", relationHref)

		var sortOption option.Option

		if cutType == "before" {
			criteria = criteria.AndLessThan(publishedField, cutDate)
			sortOption = option.SortDesc(publishedField)
		} else {
			criteria = criteria.AndGreaterThan(publishedField, cutDate)
			sortOption = option.SortAsc(publishedField)
		}

		// Try to query the database
		documents, err := service.documentIterator(ctx, userID, criteria, sortOption)

		if err != nil {
			derp.Report(derp.Wrap(err, location, "Querying database"))
			return
		}

		defer derp.ReportFunc(documents.Close)

		// Each document is bound to its reader's client, so a later load is made as that User
		client := service.AppClient()

		if !userID.IsZero() {
			client = service.UserClient(userID)
		}

		// Write documents into the result channel until done (or done)

		for value := ascache.NewValue(); documents.Next(&value); value = ascache.NewValue() {

			select {

			case <-done:
				return

			default:
				result <- streams.NewDocument(
					value.Object,
					streams.WithHTTPHeader(value.HTTPHeader),
					streams.WithMetadata(value.Metadata),
					streams.WithClient(client),
				)
			}
		}
	}()

	return result
}

// GetRecipient retrieves the recipient's ID and inbox URL
func (service *ActivityStream) GetRecipient(recipient string) (string, string, error) {

	const location = "service.ActivityStream.GetRecipient"

	document, err := service.GetActor(recipient)

	if err != nil {
		return "", "", derp.Wrap(err, location, "Loading ActivityPub Actor", recipient)
	}

	// Successssssssss.
	return document.ID(), document.Inbox().String(), nil
}

// GetActor retrieves an actor from their handle or URL
func (service *ActivityStream) GetActor(actor string) (streams.Document, error) {

	const location = "service.ActivityStream.GetActor"

	// Try to load the actor as a JSON-LD document
	document, err := service.AppClient().Load(actor)

	if err != nil {
		return streams.NilDocument(), derp.Wrap(err, location, "Loading ActivityPub Actor", actor)
	}

	// RULE: Verify that this document is an Actor (not a document or activity)
	if !document.IsActor() {
		return streams.NilDocument(), derp.NotFound(location, "Recipient is not an ActivityPub Actor", actor)
	}

	return document, nil
}

// Signature verification lives in activityStream_signature.go, which owns both the key lookup and
// the rules about when a key may be re-fetched.

// KeyPairFunc returns a function that looks up the key pair that the given local actor signs with.
func (service *ActivityStream) KeyPairFunc(actorType string, actorID primitive.ObjectID) activitypub.KeyPairFunc {

	const location = "service.ActivityStream.KeyPairFunc"

	// RULE: The cause goes to the error log, and only a short reason is returned.  Sherlock makes it
	// a 400, which some callers drop in silence, and others show to people word for word.

	return func() (string, crypto.PrivateKey, error) {

		session, cancel, err := service.newSession(10 * time.Second)
		defer cancel()

		if err != nil {
			derp.Report(derp.Wrap(err, location, "Connecting to database"))
			return "", nil, derp.Internal(location, "Database is not available")
		}

		// USE service.actorType and service.actorID to retrieve the required PEM keys.
		publicKeyID, privateKey, err := service.locatorService.GetPrivateKey(session, actorType, actorID)

		if err != nil {
			derp.Report(derp.Wrap(err, location, "Retrieving private key"))
			return "", nil, derp.Internal(location, "Signing key is not available")
		}

		return publicKeyID, privateKey, nil
	}
}

/******************************************
 * Helper Methods
 ******************************************/

// iterator reads from the database and returns a data.Iterator with the result values.
func (service *ActivityStream) documentIterator(ctx context.Context, userID primitive.ObjectID, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {

	const location = "service.ActivityStream.documentIterator"

	// Forward request to collection
	collection, err := service.collection(ctx)

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying database", criteria, derp.WithInternal())
	}

	if collection == nil {
		return nil, derp.Internal(location, "Collection cannot be nil. This should never happen.")
	}

	// RULE: Every query is limited to the documents its User may read
	return collection.Iterator(exp.And(criteria, ascache.VisibleTo(userID)), options...)
}

// collection creates a new mongodb Session and returns the mongodb Collection that stores ActivityStream documents
func (service *ActivityStream) collection(ctx context.Context) (data.Collection, error) {

	const location = "service.ActivityStream.collection"

	// NILCHECK: the common-database getter is only nil before Refresh has run
	if service.getCommonDatabase == nil {
		return nil, derp.Internal(location, "Service not initialized")
	}

	// RULE: The shared database has its own client, which refuses a Domain transaction's session,
	// so a caller's transaction never reaches it (see AGENTS.md)
	ctx = withoutTransaction(ctx)

	// Connect to the database (read live through the getter -- see the field comment)
	session, err := service.getCommonDatabase().Session(ctx)

	if err != nil {
		return nil, derp.Wrap(err, location, "Connecting to database", derp.WithInternal())
	}

	// NILCHECK: session cannot be nil.
	if session == nil {
		return nil, derp.Internal(location, "Database session is nil. This should never happen.")
	}

	// Return the collection
	return session.Collection("Document"), nil
}

/*
func (service *ActivityStream) asDocumentLink(value ascache.Value) model.DocumentLink {

	document := streams.NewDocument(value.Object)
	attributedTo := document.AttributedTo()

	return model.DocumentLink{
		ID:        document.ID(),
		InReplyTo: document.InReplyTo().ID(),
		Name:      document.Name(),
		Icon:      document.Icon().Href(),
		Summary:   document.Summary(),
		Content:   document.Content(),
		AttributedTo: model.PersonLink{
			Username:   attributedTo.PreferredUsername(),
			ProfileURL: attributedTo.ID(),
			Name:       attributedTo.Name(),
			IconURL:    attributedTo.Icon().Href(),
		},
		Published: document.Published().Unix(),
		Token:     value.Metadata.HashedID,
	}
}
*/
