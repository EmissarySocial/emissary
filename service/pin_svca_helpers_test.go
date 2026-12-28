package service

import (
	"context"
	"sync"
	"testing"

	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

/******************************************
 * Shared helpers for the svca pinning tests
 *
 * svcaSession wraps a real or in-memory session.
 * It spools post-commit tasks so tests can read
 * them, and fails named collection methods so
 * each error branch can be reached.
 ******************************************/

// errSvcaFault is the synthetic error that a svcaSession returns for a failed method
var errSvcaFault = derp.Internal("service.svcaSession", "Synthetic failure")

// svcaFault describes when one "Collection.Method" is intercepted, and the error it then returns (nil pretends success)
type svcaFault struct {
	err   error
	after int // calls that reach the database before the first interception
	times int // interceptions, or zero for every later call
	calls int
}

// svcaSession wraps a session, spooling post-commit tasks and failing the collection methods it is told to
type svcaSession struct {
	data.Session
	tasks  *postcommit.Tasks
	mutex  *sync.Mutex
	faults map[string]*svcaFault
	counts map[string]int64 // what Count answers for a collection, in place of the real count
}

// svcaWrap returns a svcaSession around the provided session, with no faults
func svcaWrap(session data.Session) svcaSession {
	return svcaSession{
		Session: session,
		tasks:   postcommit.NewTasks(),
		mutex:   &sync.Mutex{},
		faults:  map[string]*svcaFault{},
		counts:  map[string]int64{},
	}
}

// svcaMongo returns a svcaSession on a throwaway database in the local replica set
func svcaMongo(t *testing.T) svcaSession {
	t.Helper()
	_, session := newReplicaSetSession(t)
	return svcaWrap(session)
}

// svcaMemory returns a svcaSession on an in-memory database, which cannot Query or HardDelete
func svcaMemory(t *testing.T) svcaSession {
	t.Helper()
	session, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)
	return svcaWrap(session)
}

// fail makes every call to the named "Collection.Method" return errSvcaFault
func (session svcaSession) fail(names ...string) svcaSession {
	for _, name := range names {
		session.failWith(name, errSvcaFault, 0, 0)
	}
	return session
}

// failAfter makes the named "Collection.Method" succeed `after` times, then always fail
func (session svcaSession) failAfter(name string, after int) svcaSession {
	return session.failWith(name, errSvcaFault, after, 0)
}

// failWith makes the named method return err: after `after` successes, and `times` times (zero means always)
func (session svcaSession) failWith(name string, err error, after int, times int) svcaSession {
	session.mutex.Lock()
	defer session.mutex.Unlock()
	session.faults[name] = &svcaFault{err: err, after: after, times: times}
	return session
}

// pretend makes the named "Collection.Method" succeed at once, without reaching the database
func (session svcaSession) pretend(names ...string) svcaSession {
	for _, name := range names {
		session.failWith(name, nil, 0, 0)
	}
	return session
}

// failAll makes every method of the named collection return errSvcaFault
func (session svcaSession) failAll(collection string) svcaSession {
	for _, method := range []string{"Count", "Query", "Iterator", "Load", "Save", "Delete", "HardDelete"} {
		session.failWith(collection+"."+method, errSvcaFault, 0, 0)
	}
	return session
}

// heal removes every fault and every fixed count from this session
func (session svcaSession) heal() {
	session.mutex.Lock()
	defer session.mutex.Unlock()
	clear(session.faults)
	clear(session.counts)
}

// countAs makes every Count of the named collection answer the given number
func (session svcaSession) countAs(collection string, count int64) svcaSession {
	session.mutex.Lock()
	defer session.mutex.Unlock()
	session.counts[collection] = count
	return session
}

// fixedCount returns the number that Count answers for the named collection, if one is set
func (session svcaSession) fixedCount(collection string) (int64, bool) {
	session.mutex.Lock()
	defer session.mutex.Unlock()
	count, exists := session.counts[collection]
	return count, exists
}

// fault reports whether the named method is intercepted on this call, and the error it returns if so
func (session svcaSession) fault(name string) (bool, error) {

	session.mutex.Lock()
	defer session.mutex.Unlock()

	fault, exists := session.faults[name]

	if !exists {
		return false, nil
	}

	fault.calls++

	if fault.calls <= fault.after {
		return false, nil
	}

	if (fault.times > 0) && (fault.calls > fault.after+fault.times) {
		return false, nil
	}

	return true, fault.err
}

// hasFaults returns TRUE if any fault or fixed count names the collection
func (session svcaSession) hasFaults(collection string) bool {

	session.mutex.Lock()
	defer session.mutex.Unlock()

	if _, exists := session.counts[collection]; exists {
		return true
	}

	for name := range session.faults {
		if len(name) > len(collection) && name[:len(collection)+1] == collection+"." {
			return true
		}
	}

	return false
}

// Collection returns the real collection, wrapped only when a fault names one of its methods
func (session svcaSession) Collection(name string) data.Collection {

	// An unwrapped collection keeps its MongoDB type, which the raw updates in `queries` require
	if !session.hasFaults(name) {
		return session.Session.Collection(name)
	}

	return svcaCollection{Collection: session.Session.Collection(name), name: name, session: session}
}

// Context returns the wrapped context, carrying the post-commit spool
func (session svcaSession) Context() context.Context {
	return postcommit.WithContext(session.Session.Context(), session.tasks)
}

// taskNames drains the spool, and returns the name of each task in the order it was published
func (session svcaSession) taskNames() []string {

	result := make([]string, 0)

	for _, task := range session.tasks.Drain() {
		result = append(result, task.Name)
	}

	return result
}

// drainTasks drains the spool, and returns every task in the order it was published
func (session svcaSession) drainTasks() []queue.Task {
	return session.tasks.Drain()
}

// svcaCollection passes each call to the wrapped collection unless its session fails that method
type svcaCollection struct {
	data.Collection
	name    string
	session svcaSession
}

// Count fails when the session names "Count" as a fault
func (collection svcaCollection) Count(criteria exp.Expression, options ...option.Option) (int64, error) {

	if hit, err := collection.session.fault(collection.name + ".Count"); hit {
		return 0, err
	}

	if count, exists := collection.session.fixedCount(collection.name); exists {
		return count, nil
	}

	return collection.Collection.Count(criteria, options...)
}

// Query fails when the session names "Query" as a fault
func (collection svcaCollection) Query(target any, criteria exp.Expression, options ...option.Option) error {

	if hit, err := collection.session.fault(collection.name + ".Query"); hit {
		return err
	}

	return collection.Collection.Query(target, criteria, options...)
}

// Iterator fails when the session names "Iterator" as a fault, and returns an empty iterator either way
func (collection svcaCollection) Iterator(criteria exp.Expression, options ...option.Option) (data.Iterator, error) {

	if hit, err := collection.session.fault(collection.name + ".Iterator"); hit {

		// An empty iterator comes back with the error, as data-mongo and data-mock both return one
		return mockdb.NewIterator([]data.Object{}), err
	}

	return collection.Collection.Iterator(criteria, options...)
}

// Load fails when the session names "Load" as a fault
func (collection svcaCollection) Load(criteria exp.Expression, target data.Object, options ...option.Option) error {

	if hit, err := collection.session.fault(collection.name + ".Load"); hit {
		return err
	}

	return collection.Collection.Load(criteria, target, options...)
}

// Save fails when the session names "Save" as a fault
func (collection svcaCollection) Save(object data.Object, note string) error {

	if hit, err := collection.session.fault(collection.name + ".Save"); hit {
		return err
	}

	return collection.Collection.Save(object, note)
}

// Delete fails when the session names "Delete" as a fault
func (collection svcaCollection) Delete(object data.Object, note string) error {

	if hit, err := collection.session.fault(collection.name + ".Delete"); hit {
		return err
	}

	return collection.Collection.Delete(object, note)
}

// HardDelete fails when the session names "HardDelete" as a fault
func (collection svcaCollection) HardDelete(criteria exp.Expression) error {

	if hit, err := collection.session.fault(collection.name + ".HardDelete"); hit {
		return err
	}

	return collection.Collection.HardDelete(criteria)
}

// svcaClient is a streams.Client that serves fixed documents by URL, and fails every other URL
type svcaClient map[string]mapof.Any

// SetRootClient does nothing
func (client svcaClient) SetRootClient(streams.Client) {}

// Load returns the document stored for the URL, bound to this client, or a NotFound error
func (client svcaClient) Load(url string, _ ...any) (streams.Document, error) {

	value, exists := client[url]

	if !exists {
		return streams.NilDocument(), derp.NotFound("service.svcaClient.Load", "Document not found", url)
	}

	return streams.NewDocument(value, streams.WithClient(client)), nil
}

// Save does nothing
func (client svcaClient) Save(streams.Document) error {
	return nil
}

// Delete does nothing
func (client svcaClient) Delete(string) error {
	return nil
}

// svcaDocument returns a Document that can load nothing, so no test reads the network
func svcaDocument(value map[string]any) streams.Document {
	return streams.NewDocument(value, streams.WithClient(svcaClient{}))
}

// svcaRequireFault fails unless err wraps errSvcaFault
func svcaRequireFault(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	require.Contains(t, derp.RootMessage(err), "Synthetic failure")
}

// svcaServer is a data.Server whose every session and transaction fails
type svcaServer struct{}

// Session returns errSvcaFault
func (svcaServer) Session(context.Context) (data.Session, error) {
	return nil, errSvcaFault
}

// WithTransaction runs nothing, and returns errSvcaFault
func (svcaServer) WithTransaction(context.Context, data.TransactionCallbackFunc) (any, error) {
	return nil, errSvcaFault
}

// svcaFactory returns a Factory with no database, whose server-level getters answer without a panic
func svcaFactory(hostname string) *Factory {
	factory := &Factory{serverFactory: &lifecycleServerFactory{}}
	factory.config.Hostname = hostname
	return factory
}
