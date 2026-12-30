package activitypub_stream

import (
	"context"
	"encoding/json"
	"iter"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/digital-dome/dome"
	"github.com/benpate/floodgate"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// TestBoostAny_CachesOnlyWhatItsActorWrote confirms that the shared cache keeps a post its actor
// wrote, and takes everything else from the server that owns it.
func TestBoostAny_CachesOnlyWhatItsActorWrote(t *testing.T) {

	// test sends an Update that Bob signed, whose object has the address of a document on his server
	test := func(name string, path string, wantContent string, object func(host string, id string) any) {
		t.Run(name, func(t *testing.T) {

			fixture := newBoostFixture(t)
			host := fixture.remote.URL
			id := host + path

			// The genuine document is already cached
			_, err := fixture.factory.ActivityStream().AppClient().Load(id)
			require.NoError(t, err)

			require.NoError(t, BoostAny(fixture.context, streams.NewDocument(mapof.Any{
				vocab.PropertyID:     host + "/activities/1",
				vocab.PropertyType:   vocab.ActivityTypeUpdate,
				vocab.PropertyActor:  host + "/bob",
				vocab.PropertyObject: object(host, id),
			}, streams.WithClient(fixture.factory.ActivityStream().AppClient()))))

			cached, err := fixture.factory.ActivityStream().AppClient().Load(id, ascache.WithCacheOnly())
			require.NoError(t, err)
			require.Equal(t, wantContent, cached.Content())
		})
	}

	test("Bob's own post", "/notes/1", "INLINE", func(host string, id string) any {
		return mapof.Any{vocab.PropertyID: id, vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyAttributedTo: host + "/bob", vocab.PropertyContent: "INLINE"}
	})

	test("a post with no author", "/notes/1", "SERVED", func(_ string, id string) any {
		return mapof.Any{vocab.PropertyID: id, vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyContent: "INLINE"}
	})

	test("a bare URL", "/notes/1", "SERVED", func(_ string, id string) any {
		return id
	})

	test("another actor", "/carol", "SERVED", func(_ string, id string) any {
		return mapof.Any{vocab.PropertyID: id, vocab.PropertyType: vocab.ActorTypePerson, vocab.PropertyContent: "INLINE"}
	})

	test("Bob's own post, with another actor's key", "/carol", "SERVED", func(host string, id string) any {
		return mapof.Any{
			vocab.PropertyID:           id,
			vocab.PropertyType:         vocab.ObjectTypeNote,
			vocab.PropertyAttributedTo: host + "/bob",
			vocab.PropertyContent:      "INLINE",
			vocab.PropertyTag:          mapof.Any{vocab.PropertyID: id + "#main-key", vocab.PropertyPublicKeyPEM: "PEM"},
		}
	})
}

// TestCacheObject confirms that a Create's object is returned as it arrived when its actor wrote it,
// as its own server answers when not, and as an error when that server does not have it
func TestCacheObject(t *testing.T) {

	fixture := newBoostFixture(t)
	host := fixture.remote.URL

	create := func(id string, properties mapof.Any) streams.Document {
		object := mapof.Any{vocab.PropertyID: id, vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyContent: "INLINE"}

		for name, value := range properties {
			object[name] = value
		}

		return streams.NewDocument(mapof.Any{vocab.PropertyType: vocab.ActivityTypeCreate, vocab.PropertyActor: host + "/bob", vocab.PropertyObject: object})
	}

	object, err := cacheObject(fixture.context, create(host+"/notes/own", mapof.Any{vocab.PropertyAttributedTo: host + "/bob"}))
	require.NoError(t, err)
	require.Equal(t, "INLINE", object.Content())
	require.Zero(t, fixture.requestCount(), "an actor's own post is not fetched")

	object, err = cacheObject(fixture.context, create(host+"/carol", mapof.Any{vocab.PropertyType: vocab.ActorTypePerson}))
	require.NoError(t, err)
	require.Equal(t, "SERVED", object.Content())

	_, err = cacheObject(fixture.context, create(host+"/missing", nil))
	require.Error(t, err)
}

// boostMongoURI is the local MongoDB that these tests use when one answers
const boostMongoURI = "mongodb://localhost:27017/?directConnection=true"

// boostFixture is one local domain with a throwaway common database, and a remote server to load from
type boostFixture struct {
	context  Context
	factory  *service.Factory
	remote   *httptest.Server
	mutex    sync.Mutex
	requests int
}

// newBoostFixture returns a Stream inbox that boosts, on a domain named "localhost" that may load from
// a loopback address. It skips the test when there is no MongoDB.
func newBoostFixture(t *testing.T) *boostFixture {

	t.Helper()
	mongotest.Require(t, boostMongoURI)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(boostMongoURI))
	require.NoError(t, err)

	database := client.Database("emissary_hnd_aps_" + primitive.NewObjectID().Hex())

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = database.Drop(ctx)     // A leftover test database is harmless
		_ = client.Disconnect(ctx) // ...and so is a connection closed by process exit
	})

	fixture := &boostFixture{}

	// The remote server answers for every address but one
	fixture.remote = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {

		fixture.mutex.Lock()
		fixture.requests++
		fixture.mutex.Unlock()

		if request.URL.Path == "/missing" {
			http.NotFound(writer, request)
			return
		}

		writer.Header().Set("Content-Type", vocab.ContentTypeActivityPub)
		_ = json.NewEncoder(writer).Encode(map[string]any{
			vocab.AtContext:       vocab.ContextTypeActivityStreams,
			vocab.PropertyID:      fixture.remote.URL + request.URL.Path,
			vocab.PropertyType:    vocab.ObjectTypeNote,
			vocab.PropertyContent: "SERVED",
		})
	}))
	t.Cleanup(fixture.remote.Close)

	server := &boostServer{carpool: clients.NewCarpool(), queue: queue.New(), commonDatabase: database}
	t.Cleanup(server.queue.Stop)

	templateService := service.NewTemplate(service.NewFilesystem(nil), nil, nil, nil, nil, nil, nil)
	domain := config.Domain{Hostname: "localhost", ConnectString: boostMongoURI, DatabaseName: database.Name()}

	factory, err := service.NewFactory(server, domain, "", nil, nil, templateService, nil, nil, afero.NewMemMapFs(), afero.NewMemMapFs(), afero.NewMemMapFs(), nil, nil)
	require.NoError(t, err)
	t.Cleanup(factory.Close)

	session, cancel, err := factory.Session(time.Minute)
	require.NoError(t, err)
	t.Cleanup(cancel)

	stream := model.NewStream()

	server.factory = factory
	fixture.factory = factory
	fixture.context = Context{factory: factory, session: session, stream: &stream, actor: &model.StreamActor{BoostInbox: true}}

	return fixture
}

// requestCount returns the number of requests that the remote server has answered
func (fixture *boostFixture) requestCount() int {
	fixture.mutex.Lock()
	defer fixture.mutex.Unlock()
	return fixture.requests
}

// boostServer is a server factory that holds one domain
type boostServer struct {
	factory        *service.Factory
	carpool        *clients.Carpool
	queue          *queue.Queue
	commonDatabase *mongo.Database
}

// RangeDomains walks the one domain
func (server *boostServer) RangeDomains() iter.Seq[*service.Factory] {
	return func(yield func(*service.Factory) bool) { yield(server.factory) }
}

// ByHostname implements service.ServerFactory, resolving every hostname to the one domain
func (server *boostServer) ByHostname(string) (*service.Factory, error) { return server.factory, nil }

// Queue implements service.ServerFactory
func (server *boostServer) Queue() *queue.Queue { return server.queue }

// CommonDatabase implements service.ServerFactory
func (server *boostServer) CommonDatabase() *mongo.Database { return server.commonDatabase }

// Floodgate implements service.ServerFactory, returning a Gate with no records
func (server *boostServer) Floodgate() floodgate.Gate {
	return floodgate.New(floodgate.NewMemoryStore())
}

// Email implements service.ServerFactory; this domain sends no email
func (server *boostServer) Email() *service.ServerEmail { return nil }

// ClientIP implements service.ServerFactory
func (server *boostServer) ClientIP(*http.Request) string { return "" }

// Hostname implements service.ServerFactory
func (server *boostServer) Hostname(*http.Request) string { return "localhost" }

// DigitalDome implements service.ServerFactory; this domain has no firewall
func (server *boostServer) DigitalDome() *dome.Dome { return nil }

// Carpool implements service.ServerFactory
func (server *boostServer) Carpool() *clients.Carpool { return server.carpool }

// ReviveHost implements service.ServerFactory
func (server *boostServer) ReviveHost(string) {}
