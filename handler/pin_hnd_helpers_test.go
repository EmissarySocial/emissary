package handler

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/data/option"
	"github.com/benpate/digital-dome/dome"
	"github.com/benpate/exp"
	"github.com/benpate/floodgate"
	"github.com/benpate/steranko"
	"github.com/benpate/turbine/queue"
	"github.com/labstack/echo/v4"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// hndMongoURI is the local MongoDB that these tests use when one answers
const hndMongoURI = "mongodb://localhost:27017/?directConnection=true"

// hndNewSession returns a plain session on a throwaway database, and skips the test when there is no MongoDB
func hndNewSession(t *testing.T) (data.Session, *mongo.Database) {

	t.Helper()

	mongotest.Require(t, hndMongoURI)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(hndMongoURI))
	require.NoError(t, err)

	database := client.Database("emissary_hnd_handler_" + primitive.NewObjectID().Hex())

	ctx, cancel := context.WithCancel(context.Background())

	t.Cleanup(func() {
		cancel()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_ = database.Drop(cleanupCtx)     // A leftover test database is harmless
		_ = client.Disconnect(cleanupCtx) // ...and so is a connection closed by process exit
	})

	session, err := mongodb.NewServer(database).Session(ctx)
	require.NoError(t, err)

	return session, database
}

// hndServer is a server factory that holds one domain, which has no database of its own
type hndServer struct {
	factory *service.Factory
	carpool *clients.Carpool
	queue   *queue.Queue
}

// hndNewFactory returns a domain Factory with every service wired, an empty Template library, and no database
func hndNewFactory(t *testing.T, hostname string) *service.Factory {

	t.Helper()

	server := &hndServer{carpool: clients.NewCarpool(), queue: queue.New()}
	t.Cleanup(server.queue.Stop)

	templateService := service.NewTemplate(service.NewFilesystem(nil), nil, nil, nil, nil, nil, nil)

	factory, err := service.NewFactory(server, config.Domain{Hostname: hostname}, "", nil, nil, nil, templateService, nil, nil, afero.NewMemMapFs(), afero.NewMemMapFs(), afero.NewMemMapFs(), nil, nil)
	require.NoError(t, err)
	t.Cleanup(factory.Close)

	server.factory = factory
	return factory
}

// RangeDomains walks the one domain
func (server *hndServer) RangeDomains() iter.Seq[*service.Factory] {
	return func(yield func(*service.Factory) bool) { yield(server.factory) }
}

// ByHostname implements service.ServerFactory, resolving every hostname to the one domain
func (server *hndServer) ByHostname(string) (*service.Factory, error) { return server.factory, nil }

// Queue implements service.ServerFactory
func (server *hndServer) Queue() *queue.Queue { return server.queue }

// CommonDatabase implements service.ServerFactory; there is no common database
func (server *hndServer) CommonDatabase() *mongo.Database { return nil }

// Floodgate implements service.ServerFactory, returning a Gate with no records
func (server *hndServer) Floodgate() floodgate.Gate {
	return floodgate.New(floodgate.NewMemoryStore())
}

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

// hndContext returns a steranko Context for one request, and the recorder that holds its response
func hndContext(method string, target string, contentType string, body string) (*steranko.Context, *httptest.ResponseRecorder) {

	request := httptest.NewRequest(method, target, strings.NewReader(body))

	if contentType != "" {
		request.Header.Set(echo.HeaderContentType, contentType)
	}

	recorder := httptest.NewRecorder()

	return &steranko.Context{Context: echo.New().NewContext(request, recorder)}, recorder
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

// Save fails when the session names "Collection.Save"
func (collection hndFailingCollection) Save(object data.Object, note string) error {

	if collection.failures[collection.name+".Save"] {
		return errHndForced
	}

	return collection.Collection.Save(object, note)
}

// HardDelete fails when the session names "Collection.HardDelete"
func (collection hndFailingCollection) HardDelete(criteria exp.Expression) error {

	if collection.failures[collection.name+".HardDelete"] {
		return errHndForced
	}

	return collection.Collection.HardDelete(criteria)
}
