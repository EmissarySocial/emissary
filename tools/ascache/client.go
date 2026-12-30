// Package ascache is a streams.Client middleware that stores every document it loads in the common
// database, so that a repeated read is answered without contacting the origin.  It decides freshness
// from the Cache-Control headers that ascacherules writes just above it, and it stamps its own
// answers with X-Hannibal-Cache so a caller can tell a cached document from a fresh one.
//
// Two load options change what "answer" means.  WithWriteOnly forces a reload past the cached copy,
// and WithMinAge bounds how often that forced reload may actually reach the origin -- a cooldown that
// is on by default, because a remote peer can provoke a forced reload at a URL of its choosing.
//
// A load has three phases on three separate budgets: the cache read and the cache write each get
// WithDatabaseTimeout, and the HTTP fetch between them gets WithFetchTimeout, carried down to
// remote as a context.  One budget across all three is the defect in BUG-140.
package ascache

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/EmissarySocial/emissary/tools/asnormalizer"
	"github.com/EmissarySocial/emissary/tools/cacheheader"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	remoteoptions "github.com/benpate/remote/options"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Client is a streams.Client wrapper that caches loaded documents in the common database.
type Client struct {
	commonDatabase data.Server
	queue          *queue.Queue
	innerClient    streams.Client
	rootClient     streams.Client
	hostname       string
	actorType      string
	actorID        primitive.ObjectID
	obeyHeaders    bool
	failures       *FailureMemo
}

// New returns a fully initialized Client object
func New(innerClient streams.Client, queue *queue.Queue, commonDatabase data.Server, actorType string, actorID primitive.ObjectID, hostname string, options ...ClientOptionFunc) *Client {

	// Create a default client
	result := &Client{
		commonDatabase: commonDatabase,
		queue:          queue,
		innerClient:    innerClient,
		hostname:       hostname,
		actorType:      actorType,
		actorID:        actorID,
		obeyHeaders:    true,
	}

	// Default our child's "RootClient" to our current value.
	// This may be overridden by a parent, and SetRootClient skips a missing child
	result.SetRootClient(result)

	// Apply option functions to the client
	result.WithOptions(options...)

	// Woot woot.
	return result
}

// WithOptions applies one or more options to the Client
func (client *Client) WithOptions(options ...ClientOptionFunc) {
	for _, option := range options {
		option(client)
	}
}

/******************************************
 * Hannibal HTTP Client Methods
 ******************************************/

// SetRootClient applies a "top level" client (which is needed by some hannibal client implementations)
func (client *Client) SetRootClient(rootClient streams.Client) {
	client.rootClient = rootClient
	if client.innerClient != nil {
		client.innerClient.SetRootClient(rootClient)
	}
}

// Load retrieves a URL from the cache/interweb, returning it as a streams.Document
func (client *Client) Load(url string, options ...any) (streams.Document, error) {

	const location = "ascache.Client.Load"

	// Get load config
	config := NewLoadConfig(options...)

	// Create a new database session and connect to the document cach collection
	session, cancel, err := client.timeoutSession(config.databaseTimeout)

	if err != nil {
		return streams.NilDocument(), derp.Wrap(err, location, "Connecting to database")
	}

	if session == nil {
		return streams.NilDocument(), derp.Internal(location, "Database session is nil.  This should never happen")
	}

	defer cancel()

	// Remember whether the cache already holds a copy, even one too old to serve
	seenBefore := false

	// There are multiple reasons we might try the cache (minAge or isReadAllowed)
	if config.tryCache() {

		// Try to find the document in the cache
		value := NewValue()

		if err := client.loadForActor(session, url, &value); err == nil {

			seenBefore = true

			// RULE: A load that may not fetch takes whatever copy the cache has, and starts no revalidation
			if config.notFetchAllowed() {
				return client.asCachedDocument(value), nil
			}

			// RULE: The cooldown answers only for a caller that has opted OUT of the TTL. For a normal
			// read the TTL is the authority -- a cooldown that outranked it would silently extend every
			// window shorter than itself, and Collections are capped at 60s on purpose.
			if config.notReadAllowed() && value.IsWithinMinAge(config.minAge) {
				return client.asCachedDocument(value), nil
			}

			// If the cache is allowed then check it here. A caller that allows stale copies also takes an expired one.
			if config.isReadAllowed() && (value.NotExpired() || config.allowStale) {

				// If this value is stale (or expired), then trigger a background revalidation.
				// A private copy is not revalidated, because the task is not signed as its actor.
				if value.ActorID.IsZero() && value.ShouldRevalidate() {
					client.revalidate(&value)
				}

				// Return cached document to the caller (no HTTP call required)
				return client.asCachedDocument(value), nil
			}
		}
	}

	// RULE: A load that may not fetch ends here.  It does not reach the inner client.
	if config.notFetchAllowed() {
		return streams.NilDocument(), derp.NotFound(location, "Document is not cached", url)
	}

	// RULE: A normal read does not wait on a server that just failed; a forced reload still tries
	if client.failures != nil && config.isReadAllowed() && client.failures.failedRecently(url) {
		return streams.NilDocument(), derp.BadGateway(location, "Document failed to load recently; not retrying yet", url)
	}

	// RULE: Without an inner client there is nowhere to fetch from, so only cached documents are served
	if client.innerClient == nil {
		return streams.NilDocument(), derp.Internal(location, "Cache has no inner client to fetch from", url)
	}

	// Pass the request to the inner client, bounding the fetch by its own budget. Our context
	// goes FIRST: remote applies each hook in order and WithContext assigns, so a caller who
	// supplies a context of their own lands after ours and wins.
	fetchCtx, fetchCancel := timeoutContext(config.fetchTimeout)
	defer fetchCancel()

	fetchOptions := slices.Concat([]any{remoteoptions.WithContext(fetchCtx)}, options)

	result, err := client.innerClient.Load(url, fetchOptions...)

	if err != nil {

		// A server or network failure or a 403 is remembered; other 4xx answers are real and come back quickly
		if client.failures != nil && isRememberedFailure(err) {
			client.failures.remember(url)
		}

		// If the original document is gone, and we're forcing a reload, then remove the value from the cache.
		// RULE: The origin's 404 is the answer; a failed cleanup is logged, never returned in its place
		if derp.IsNotFound(err) && config.isWriteAllowed() {
			if inner := client.Delete(url); inner != nil {
				derp.Report(derp.Wrap(inner, location, "Removing document from cache", url))
			}
		}

		return result, derp.Wrap(err, location, "Loading document from inner client", url)
	}

	if client.failures != nil {
		client.failures.forget(url)
	}

	// RULE: A document from the interweb does not get to claim it came from our cache.
	// This is the trust boundary for the X-Hannibal-* headers, and it must run BEFORE the document is
	// either cached or returned -- a forged header that is never persisted is still believed once.
	// Sanitizing inbound values is normally assanitizer's job, but assanitizer sits BELOW us in the
	// client stack and importing these constants there would make an import cycle.
	stripCacheHeaders(result)

	// If we're allowed to write to the cache, then try to update it here

	if config.isWriteAllowed() {
		value := asValue(result)

		// RULE: the write gets a budget of its own. The session context has been running since
		// before the fetch above, which does not share this deadline, so it may already be spent.
		writeCtx, writeCancel := timeoutContext(config.databaseTimeout)
		defer writeCancel()

		if err := client.save(writeCtx, url, &value); err != nil {
			derp.Report(derp.Wrap(err, location, "Writing document to cache.. continuing process.."))
		}

		client.countRelatedDocuments(result)
	}

	// RULE: The stamp goes on a copy of the header, so it is never stored.  A caller reads it
	// to tell a refetched document from one that is new to this server (BUG-183).
	if seenBefore {
		stampSeenBefore(&result)
	}

	// Return the result (streams.Document) to the caller
	return result, nil
}

// Save writes a document into the cache directly, without loading it from its origin first. A client
// that has an actor writes that actor's own copy, whatever the document's addressing.
func (client *Client) Save(document streams.Document) error {

	const location = "ascache.Client.Save"

	// Get a new database session
	ctx, cancel := timeoutContext(directWriteTimeout)
	defer cancel()

	// Save the document/value to the database
	value := asValue(document)

	// RULE: The origin did not vouch for this document, so it is not offered to any other actor
	value.ActorID = client.actorID

	if err := client.save(ctx, document.ID(), &value); err != nil {
		return derp.Wrap(err, location, "Putting document into cache")
	}

	return nil
}

// Delete removes a single document from the cache
func (client *Client) Delete(url string) error {

	const location = "ascache.Client.Delete"

	// Connect to the database; get a session and collection
	ctx, cancel := timeoutContext(directDeleteTimeout)
	defer cancel()

	session, err := client.session(ctx)

	if err != nil {
		return derp.Wrap(err, location, "Unable to connect to ActivityStream cache", url)
	}

	collection := client.collection(session)

	// Load the document from the database (to recalculate statistics after delete).
	// This read names no actor, because the value is not returned to the caller.
	value := NewValue()
	if err := client.load(session, exp.Equal("urls", url), &value); err != nil {

		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Loading cached ActivityStream document", url)
	}

	// Delete the document from the cache, with every actor's private copy of it
	criteria := exp.Equal("urls", url)

	if err := collection.HardDelete(criteria); err != nil {
		return derp.Wrap(err, location, "Deleting", url)
	}

	// Maybe recalculate statistics
	if value.Metadata.HasRelationship() {
		if err := client.CalcParentRelationships(session, value.Metadata.RelationType, value.Metadata.RelationHref); err != nil {
			return derp.Wrap(err, location, "Calculating statistics", url)
		}
	}

	// Success!
	return nil
}

/******************************************
 * Database Methods
 ******************************************/

// timeoutSession opens a database session that cancels itself after the provided duration
func (client *Client) timeoutSession(timeout time.Duration) (data.Session, context.CancelFunc, error) {

	const location = "ascache.Client.timeoutSession"

	ctx, cancel := timeoutContext(timeout)
	session, err := client.session(ctx)

	if err != nil {
		cancel()
		return nil, nil, derp.Wrap(err, location, "Connecting to common database")
	}

	return session, cancel, nil
}

// session opens a new database session for the common (cache) database
func (client *Client) session(ctx context.Context) (data.Session, error) {

	const location = "ascache.Client.session"

	if client.commonDatabase == nil {
		return nil, derp.Internal(location, "Common Database is not initialized")
	}

	session, err := client.commonDatabase.Session(ctx)

	if err != nil {
		return nil, derp.Wrap(err, location, "Connecting to common database")
	}

	// RULE: Every caller uses the session straight away, so a nil one must be an error here
	if session == nil {
		return nil, derp.Internal(location, "Database session is nil.  This should never happen.")
	}

	return session, nil
}

// save adds/updates a document in the cache
func (client *Client) save(ctx context.Context, url string, value *Value) error {

	const location = "ascache.Client.save"

	// RULE: A document marked NoStore is never written, whichever path reached here.  The normalizer
	// marks its stub this way, and caching the stub would serve it as the document to every user.
	if value.Metadata.NoStore {
		return nil
	}

	// RULE: A document is written only when the lookup key is on its id's host.  A host may speak
	// only for its own ids, so any other key, or a document with no id, vouches for nothing. (BUG-223)
	documentID := value.Object.GetString("id")

	if uri.NotSameHost(url, documentID) {
		return nil
	}

	// RULE: There must be a database to write to
	if client.commonDatabase == nil {
		return derp.Internal(location, "Common Database is not initialized", url)
	}

	// RULE: A document that is not public, or that already names its actor, is kept for that actor and
	// no one else. A client with no actor keeps no copy, so the document is fetched each time.
	isPrivate := !value.ActorID.IsZero() || isPrivateDocument(value.Object)
	value.ActorID = primitive.NilObjectID

	if isPrivate {

		if client.actorID.IsZero() {
			return nil
		}

		value.ActorID = client.actorID
	}

	_, err := client.commonDatabase.WithTransaction(ctx, func(session data.Session) (any, error) {

		// Write to trace log

		// Calculate caching rules and exit if cache is not allowed.
		cacheControl := cacheheader.Parse(value.HTTPHeader)
		if client.obeyHeaders && cacheControl.NotCacheAllowed() {
			return nil, nil
		}

		// RULE: The origin's no-store is honored for a document that is not public
		if isPrivate && cacheControl.NoStore {
			return nil, nil
		}

		// File the document under its id and the key that found it.  The rule above has already
		// put both on one host, so the key is an alias the id's own host vouches for. (BUG-01)
		value.AppendURL(documentID)
		value.AppendURL(url)

		// Try to load an existing/duplicate values using the object.id field.
		// There may be multiple URLs that point to the same document, so we're
		// doing this check HERE using the object.id field.

		if err := client.removeDuplicates(session, value.ActorID, value.URLs...); err != nil {
			return nil, derp.Wrap(err, location, "Searching for duplicate document in cache")
		}

		// Some calculations before we save the value
		value.Received = time.Now().Unix()
		value.calcPublished()
		value.calcExpires(cacheControl)
		value.calcRevalidates(cacheControl)

		// Try to upsert the document into the cache
		collection := client.collection(session)
		if err := collection.Save(value, "updated"); err != nil {
			return nil, derp.Wrap(err, location, "Saving cached value", url)
		}

		// Maybe recalculate statistics
		if value.Metadata.HasRelationship() {
			if err := client.CalcParentRelationships(session, value.Metadata.RelationType, value.Metadata.RelationHref); err != nil {
				return nil, derp.Wrap(err, location, "Calculating relationships", url)
			}
		}

		// Success.
		return nil, nil
	})

	return err
}

// removeDuplicates removes the values that have duplicate URLs and belong to the same actor, or
// to everyone when the actor is zero
func (client *Client) removeDuplicates(session data.Session, actorID primitive.ObjectID, urls ...string) error {

	const location = "ascache.Client.removeDuplicates"

	collection := client.collection(session)

	criteria := exp.In("urls", urls).And(ownedBy(actorID))

	if err := collection.HardDelete(criteria); err != nil {
		return derp.Wrap(err, location, "Removing duplicate documents from cache", urls)
	}

	return nil
}

// collection returns the "Document" collection, where all cached Values are stored
func (client *Client) collection(session data.Session) data.Collection {
	return session.Collection("Document")
}

// countRelatedDocuments triggers a follow-up task to count related documents.
func (client *Client) countRelatedDocuments(document streams.Document) {

	// DISABLING THIS FUNCTION UNTIL WE HAVE A MORE EFFICIENT WAY TO DO THIS.

	/*
		// Do not count related documents for Actors
		if document.IsActor() {
			return
		}

		// Do not count related documents for Collections
		if document.IsCollection() {
			return
		}

		url := document.ID()

		// Schedule a follow-up to count related documents (in 30 seconds)
		client.queue.NewTask(
			"CountRelatedDocuments",
			mapof.Any{
				"url":       url,
				"hostname":      client.hostname,
				"actorType": client.actorType,
				"actorID":   client.actorID,
			},
			queue.WithSignature(url+"#CountRelatedDocuments"),
			queue.WithDelaySeconds(30),
		)
	*/
}

// asCachedDocument converts a Value into a streams.Document that is STAMPED as having come from the
// cache, so that callers can tell a cached answer from a fresh one.
func (client *Client) asCachedDocument(value Value) streams.Document {

	// The stamp is written to the in-memory copy only; it is never saved back to the database.
	// service.ActivityStream reads it (via FromCache) to decide whether a failed signature is worth
	// re-checking against a freshly loaded key. (BUG-22)
	// A row saved with "httpHeader": null loads with no header map to stamp.
	if value.HTTPHeader == nil {
		value.HTTPHeader = make(http.Header)
	}

	value.HTTPHeader.Set(HeaderHannibalCache, "true")
	value.HTTPHeader.Set(HeaderHannibalCacheDate, time.Now().Format(time.RFC3339))

	return client.asDocument(value)
}

// asDocument converts a Document into a fully-populated streams.Document
func (client *Client) asDocument(value Value) streams.Document {

	result := streams.NewDocument(
		value.Object,
		streams.WithClient(client.rootClient),
		streams.WithMetadata(value.Metadata),
		streams.WithHTTPHeader(value.HTTPHeader),
	)

	// RULE: A row saved before BUG-383 has no hashed ID, and a page that names its elements by
	// that ID would give every such document the same name. The ID alone decides it, so fill it in.
	if result.Metadata.HashedID == "" {
		if documentID := result.ID(); documentID != "" {
			result.Metadata.HashedID = asnormalizer.HashedID(documentID)
		}
	}

	return result
}

/******************************************
 * Other Queries
 ******************************************/

// load loads a Value from the cache using any criteria expression.
func (client *Client) load(session data.Session, criteria exp.Expression, value *Value) error {

	const location = "ascache.Client.load"

	// Get the database connection
	collection := client.collection(session)

	// Query the cache database
	if err := collection.Load(criteria, value); err != nil {
		return derp.Wrap(err, location, "Loading cached value", criteria)
	}

	// Success.
	return nil
}

// revalidate queues a background task to refresh this Value, if its cache rules say it is stale
func (client *Client) revalidate(value *Value) {

	// If we're allowed to write to the cache, then do it.
	if client.queue != nil && value.ShouldRevalidate() {

		documentID := value.DocumentID()

		client.queue.NewTask(
			"ReindexActivityStream",
			mapof.Any{
				"hostname": client.hostname,
				"url":      documentID,
			},
			queue.WithSignature(documentID),
		)
	}
}
