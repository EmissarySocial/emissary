package consumer

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/digital-dome/dome"
	"github.com/benpate/exp"
	"github.com/benpate/floodgate"
	"github.com/benpate/turbine/queue"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// hndMongoURI is the local MongoDB that these tests use when one answers
const hndMongoURI = "mongodb://localhost:27017/?directConnection=true"

// hndNewDatabase returns a throwaway database on the local MongoDB, and skips the test when there is none
func hndNewDatabase(t *testing.T) *mongo.Database {

	t.Helper()

	mongotest.Require(t, hndMongoURI)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(hndMongoURI))
	require.NoError(t, err)

	database := client.Database("emissary_hnd_consumer_" + primitive.NewObjectID().Hex())

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = database.Drop(ctx)     // A leftover test database is harmless
		_ = client.Disconnect(ctx) // ...and so is a connection closed by process exit
	})

	return database
}

// hndNewSession returns a plain session on the provided database
func hndNewSession(t *testing.T, database *mongo.Database) data.Session {

	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	session, err := mongodb.NewServer(database).Session(ctx)
	require.NoError(t, err)

	return session
}

// hndDisconnectedDatabase returns a database handle whose client is closed, so every call fails at once
func hndDisconnectedDatabase(t *testing.T) *mongo.Database {

	t.Helper()

	// Connect is lazy, and the address is never dialed because the client closes first
	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI("mongodb://127.0.0.1:1/?directConnection=true"))
	require.NoError(t, err)
	require.NoError(t, client.Disconnect(context.Background()))

	return client.Database("emissary_hnd_disconnected")
}

// hndServer is a server factory that holds one domain with no database of its own. It satisfies
// both the consumer's ServerFactory and the one that service.NewFactory takes.
type hndServer struct {
	factory        *service.Factory
	carpool        *clients.Carpool
	queue          *queue.Queue
	recorder       *hndRecorder
	gate           floodgate.Gate
	commonDatabase func() *mongo.Database
	hostnameError  error
}

// hndNewServer returns a server factory whose one domain answers to the provided hostname
func hndNewServer(t testing.TB, hostname string) *hndServer {

	t.Helper()

	recorder := &hndRecorder{}

	server := &hndServer{
		carpool:        clients.NewCarpool(),
		recorder:       recorder,
		gate:           floodgate.New(floodgate.NewMemoryStore()),
		commonDatabase: func() *mongo.Database { return nil },
	}

	// No worker runs, and every task that is not inline waits in the recorder's storage
	server.queue = queue.New(queue.WithConsumers(recorder), queue.WithStorage(recorder), queue.WithRunImmediatePriority(-1))
	t.Cleanup(server.queue.Stop)

	factory, err := service.NewFactory(server, config.Domain{Hostname: hostname}, "", nil, nil, nil, nil, nil, nil, afero.NewMemMapFs(), afero.NewMemMapFs(), afero.NewMemMapFs(), nil, nil)
	require.NoError(t, err)
	t.Cleanup(factory.Close)

	server.factory = factory
	return server
}

// RangeDomains implements the ServerFactory interface, walking the one domain
func (server *hndServer) RangeDomains() iter.Seq[*service.Factory] {
	return func(yield func(*service.Factory) bool) { yield(server.factory) }
}

// ByHostname implements the ServerFactory interface, resolving every hostname to the one domain
func (server *hndServer) ByHostname(string) (*service.Factory, error) {

	if server.hostnameError != nil {
		return nil, server.hostnameError
	}

	return server.factory, nil
}

// Queue implements the ServerFactory interface
func (server *hndServer) Queue() *queue.Queue { return server.queue }

// CommonDatabase implements the ServerFactory interface, asking the test for the database each time
func (server *hndServer) CommonDatabase() *mongo.Database { return server.commonDatabase() }

// AllowPrivateIPs implements the ServerFactory interface
func (server *hndServer) AllowPrivateIPs() bool { return false }

// Floodgate implements the ServerFactory interface, returning a Gate with no records
func (server *hndServer) Floodgate() floodgate.Gate { return server.gate }

// Email implements service.ServerFactory; this domain sends no email
func (server *hndServer) Email() *service.ServerEmail { return nil }

// ClientIP implements service.ServerFactory
func (server *hndServer) ClientIP(*http.Request) string { return "" }

// Hostname implements service.ServerFactory
func (server *hndServer) Hostname(*http.Request) string { return server.factory.Hostname() }

// DigitalDome implements service.ServerFactory; this domain has no firewall
func (server *hndServer) DigitalDome() *dome.Dome { return nil }

// Carpool implements service.ServerFactory
func (server *hndServer) Carpool() *clients.Carpool { return server.carpool }

// ReviveHost implements service.ServerFactory, and revives nothing
func (server *hndServer) ReviveHost(string) {}

// hndRecorder is a queue.Consumer and queue.Storage that records every task published or stored
type hndRecorder struct {
	mutex     sync.Mutex
	published []queue.Task
}

// OnPublish records the task. Implements the queue.Consumer interface.
func (recorder *hndRecorder) OnPublish(task *queue.Task) error {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	recorder.published = append(recorder.published, *task)
	return nil
}

// Run claims every task and does nothing. Implements the queue.Consumer interface.
func (recorder *hndRecorder) Run(queue.Task) queue.Result { return queue.Success() }

// OnSuccess does nothing. Implements the queue.Consumer interface.
func (recorder *hndRecorder) OnSuccess(queue.Task) error { return nil }

// OnError does nothing. Implements the queue.Consumer interface.
func (recorder *hndRecorder) OnError(queue.Task, error) error { return nil }

// OnFailure does nothing. Implements the queue.Consumer interface.
func (recorder *hndRecorder) OnFailure(queue.Task, error) error { return nil }

// GetTasks hands no task back, so a stored task never runs. Implements the queue.Storage interface.
func (recorder *hndRecorder) GetTasks() ([]queue.Task, error) { return nil, nil }

// SaveTask keeps nothing, because OnPublish has already recorded the task. Implements the queue.Storage interface.
func (recorder *hndRecorder) SaveTask(queue.Task) error { return nil }

// DeleteTask does nothing. Implements the queue.Storage interface.
func (recorder *hndRecorder) DeleteTask(string) error { return nil }

// DeleteTaskBySignature does nothing. Implements the queue.Storage interface.
func (recorder *hndRecorder) DeleteTaskBySignature(string) error { return nil }

// LogFailure does nothing. Implements the queue.Storage interface.
func (recorder *hndRecorder) LogFailure(queue.Task) error { return nil }

// names returns the name of every published task, in order
func (recorder *hndRecorder) names() []string {

	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()

	result := make([]string, 0, len(recorder.published))

	for _, task := range recorder.published {
		result = append(result, task.Name)
	}

	return result
}

// errHndForced is the error that a failing collection returns
var errHndForced = errors.New("forced failure")

// hndFailingSession wraps a session, and fails the named operations on the named collections
type hndFailingSession struct {
	data.Session
	failures map[string]bool // keyed "Collection.Operation"
}

// Collection returns the wrapped collection, which fails the operations the session names
func (session hndFailingSession) Collection(name string) data.Collection {
	return hndFailingCollection{Collection: session.Session.Collection(name), name: name, failures: session.failures}
}

// hndFailingCollection wraps a collection, and fails the operations its session names
type hndFailingCollection struct {
	data.Collection
	name     string
	failures map[string]bool
}

// Load fails when the session names "Collection.Load"
func (collection hndFailingCollection) Load(criteria exp.Expression, target data.Object, options ...option.Option) error {

	if collection.failures[collection.name+".Load"] {
		return errHndForced
	}

	return collection.Collection.Load(criteria, target, options...)
}

// Iterator fails when the session names "Collection.Iterator"
func (collection hndFailingCollection) Iterator(criteria exp.Expression, options ...option.Option) (data.Iterator, error) {

	if collection.failures[collection.name+".Iterator"] {
		return nil, errHndForced
	}

	return collection.Collection.Iterator(criteria, options...)
}

// HardDelete fails when the session names "Collection.HardDelete"
func (collection hndFailingCollection) HardDelete(criteria exp.Expression) error {

	if collection.failures[collection.name+".HardDelete"] {
		return errHndForced
	}

	return collection.Collection.HardDelete(criteria)
}

// hndReporter keeps the errors that derp.Report fans out
type hndReporter struct {
	mutex    sync.Mutex
	reported []error
}

// Report records the error. Implements derp's plugin interface.
func (reporter *hndReporter) Report(err error) {
	reporter.mutex.Lock()
	defer reporter.mutex.Unlock()
	reporter.reported = append(reporter.reported, err)
}

// messages returns the message of every reported error, in order
func (reporter *hndReporter) messages() []string {

	reporter.mutex.Lock()
	defer reporter.mutex.Unlock()

	result := make([]string, 0, len(reporter.reported))

	for _, err := range reporter.reported {
		result = append(result, derp.Message(err))
	}

	return result
}

// hndCaptureReports sends every derp.Report to the returned reporter until the test ends
func hndCaptureReports(t *testing.T) *hndReporter {

	t.Helper()

	reporter := &hndReporter{}
	derp.SetReporters(reporter)
	t.Cleanup(func() { derp.SetReporters() })

	return reporter
}
