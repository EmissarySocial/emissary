package ascache

import (
	"context"
	"net/http"
	"sync"

	"github.com/EmissarySocial/emissary/tools/cacheheader"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// toolsServer is a fakeServer whose every database operation can be made to fail
type toolsServer struct {
	*fakeServer
	sessionErr     error    // Returned by Session
	nilSession     bool     // When TRUE, Session returns a nil session and no error
	transactionErr error    // Returned by WithTransaction before the callback runs
	loadErr        error    // Returned by Collection.Load
	saveErr        error    // Returned by Collection.Save
	hardDeleteErr  error    // Returned by Collection.HardDelete
	collections    []string // Every collection name requested, in order
}

// toolsNewServer returns an empty toolsServer with no failures set
func toolsNewServer() *toolsServer {
	return &toolsServer{fakeServer: newFakeServer()}
}

// Session returns a session bound to this server, or the configured failure
func (server *toolsServer) Session(ctx context.Context) (data.Session, error) {

	if server.sessionErr != nil {
		return nil, server.sessionErr
	}

	if server.nilSession {
		return nil, nil
	}

	return &toolsSession{server: server, ctx: ctx}, nil
}

// WithTransaction runs the callback against a session, or returns the configured failure
func (server *toolsServer) WithTransaction(ctx context.Context, fn data.TransactionCallbackFunc) (any, error) {

	if server.transactionErr != nil {
		return nil, server.transactionErr
	}

	return fn(&toolsSession{server: server, ctx: ctx})
}

// toolsSession is a data.Session over a toolsServer
type toolsSession struct {
	server *toolsServer
	ctx    context.Context
}

// Collection records the requested name and returns the shared collection
func (session *toolsSession) Collection(name string) data.Collection {
	session.server.collections = append(session.server.collections, name)

	return &toolsCollection{
		fakeCollection: &fakeCollection{server: session.server.fakeServer, ctx: session.ctx},
		server:         session.server,
	}
}

// Context returns this session's context
func (session *toolsSession) Context() context.Context {
	return session.ctx
}

// Close implements data.Session and releases nothing
func (session *toolsSession) Close() {}

// toolsCollection is a fakeCollection that fails where its toolsServer says to
type toolsCollection struct {
	*fakeCollection
	server *toolsServer
}

// Load returns the configured failure, or the first stored Value matching the criteria
func (collection *toolsCollection) Load(criteria exp.Expression, target data.Object, options ...option.Option) error {

	if collection.server.loadErr != nil {
		return collection.server.loadErr
	}

	return collection.fakeCollection.Load(criteria, target, options...)
}

// Save returns the configured failure, or stores the Value
func (collection *toolsCollection) Save(object data.Object, note string) error {

	if collection.server.saveErr != nil {
		return collection.server.saveErr
	}

	return collection.fakeCollection.Save(object, note)
}

// HardDelete returns the configured failure, or removes every Value matching the criteria
func (collection *toolsCollection) HardDelete(criteria exp.Expression) error {

	if collection.server.hardDeleteErr != nil {
		return collection.server.hardDeleteErr
	}

	return collection.fakeCollection.HardDelete(criteria)
}

// toolsOrigin is a streams.Client that stands in for the origin, with a scripted answer per URL
type toolsOrigin struct {
	documents    map[string]map[string]any // The document served for each URL
	errors       map[string]error          // The error returned for each URL, checked first
	cacheControl string                    // The Cache-Control header on every answer
	calls        []string                  // Every URL loaded, in order
	rootClients  []streams.Client          // Every root client this origin was given, in order
}

// toolsNewOrigin returns an origin with no documents, whose answers are cacheable for an hour
func toolsNewOrigin() *toolsOrigin {
	return &toolsOrigin{
		documents:    make(map[string]map[string]any),
		errors:       make(map[string]error),
		cacheControl: "max-age=3600",
	}
}

// SetRootClient records the root client
func (origin *toolsOrigin) SetRootClient(rootClient streams.Client) {
	origin.rootClients = append(origin.rootClients, rootClient)
}

// Load records the call, then returns the scripted error, the scripted document, or a NotFound
func (origin *toolsOrigin) Load(url string, _ ...any) (streams.Document, error) {

	origin.calls = append(origin.calls, url)

	if err := origin.errors[url]; err != nil {
		return streams.NilDocument(), err
	}

	value, found := origin.documents[url]

	if !found {
		return streams.NilDocument(), derp.NotFound("ascache.toolsOrigin.Load", "No document", url)
	}

	header := make(http.Header)

	if origin.cacheControl != "" {
		header.Set(cacheheader.HeaderCacheControl, origin.cacheControl)
	}

	return streams.NewDocument(value, streams.WithHTTPHeader(header)), nil
}

// Save implements streams.Client and stores nothing
func (origin *toolsOrigin) Save(streams.Document) error { return nil }

// Delete implements streams.Client and removes nothing
func (origin *toolsOrigin) Delete(string) error { return nil }

// toolsNewClient returns a cache Client over a toolsServer and a toolsOrigin
func toolsNewClient(options ...ClientOptionFunc) (*Client, *toolsOrigin, *toolsServer) {

	origin := toolsNewOrigin()
	server := toolsNewServer()
	client := New(origin, nil, server, "Application", primitive.NilObjectID, "test.example", options...)

	return client, origin, server
}

// toolsStorage is a queue.Storage that records every Task published to its queue
type toolsStorage struct {
	mutex sync.Mutex
	tasks []queue.Task
}

// toolsNewQueue returns an unstarted Queue, and the storage that records every Task published to it
func toolsNewQueue() (*queue.Queue, *toolsStorage) {

	storage := &toolsStorage{}

	// The pre-processor sees every Task, including the unsigned ones that skip storage
	record := func(task *queue.Task) error {
		storage.mutex.Lock()
		defer storage.mutex.Unlock()

		storage.tasks = append(storage.tasks, *task)
		return nil
	}

	return queue.New(queue.WithStorage(storage), queue.WithPreProcessor(record)), storage
}

// GetTasks implements queue.Storage and returns nothing to run
func (storage *toolsStorage) GetTasks() ([]queue.Task, error) {
	return nil, nil
}

// SaveTask implements queue.Storage and keeps nothing
func (storage *toolsStorage) SaveTask(queue.Task) error {
	return nil
}

// DeleteTask implements queue.Storage and removes nothing
func (storage *toolsStorage) DeleteTask(string) error {
	return nil
}

// DeleteTaskBySignature implements queue.Storage and removes nothing
func (storage *toolsStorage) DeleteTaskBySignature(string) error {
	return nil
}

// LogFailure implements queue.Storage and records nothing
func (storage *toolsStorage) LogFailure(queue.Task) error {
	return nil
}

// saved returns a copy of every Task published so far
func (storage *toolsStorage) saved() []queue.Task {
	storage.mutex.Lock()
	defer storage.mutex.Unlock()

	return append([]queue.Task{}, storage.tasks...)
}
