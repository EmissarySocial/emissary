package activitypub_application

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/digital-dome/dome"
	"github.com/benpate/floodgate"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// receiveAnnounceConnection is the local replica set that these tests run against
const receiveAnnounceConnection = "mongodb://localhost:27017/?directConnection=true"

// receiveAnnounceRelay is the actor of the relay that sends every Announce below
const receiveAnnounceRelay = "https://relay.social/actor"

/******************************************
 * A domain on the local replica set
 ******************************************/

// receiveAnnounceServer is a server factory whose one domain, and the common database, are real databases
type receiveAnnounceServer struct {
	factory *service.Factory
	common  *mongo.Database
	queue   *queue.Queue
}

// ByHostname implements service.ServerFactory, resolving every hostname to the one domain
func (server *receiveAnnounceServer) ByHostname(string) (*service.Factory, error) {
	return server.factory, nil
}

// Email implements service.ServerFactory; this domain sends no email
func (server *receiveAnnounceServer) Email() *service.ServerEmail { return nil }

// ClientIP implements service.ServerFactory
func (server *receiveAnnounceServer) ClientIP(*http.Request) string { return "" }

// Hostname implements service.ServerFactory
func (server *receiveAnnounceServer) Hostname(*http.Request) string { return "example.com" }

// DigitalDome implements service.ServerFactory; this domain has no firewall
func (server *receiveAnnounceServer) DigitalDome() *dome.Dome { return nil }

// Carpool implements service.ServerFactory
func (server *receiveAnnounceServer) Carpool() *clients.Carpool { return clients.NewCarpool() }

// Queue implements service.ServerFactory
func (server *receiveAnnounceServer) Queue() *queue.Queue { return server.queue }

// CommonDatabase implements service.ServerFactory
func (server *receiveAnnounceServer) CommonDatabase() *mongo.Database { return server.common }

// Floodgate implements service.ServerFactory, returning a Gate with no records
func (server *receiveAnnounceServer) Floodgate() floodgate.Gate {
	return floodgate.New(floodgate.NewMemoryStore())
}

// ReviveHost implements service.ServerFactory, and revives nothing
func (server *receiveAnnounceServer) ReviveHost(string) {}

// newReceiveAnnounceContext returns an inbox Context for a delivery that receiveAnnounceRelay signed,
// the domain's database, and the spool that holds the tasks it publishes
func newReceiveAnnounceContext(t *testing.T) (Context, *mongo.Database, *postcommit.Tasks) {

	t.Helper()

	mongotest.RequireReplicaSet(t, receiveAnnounceConnection)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(receiveAnnounceConnection))
	require.NoError(t, err)

	suffix := primitive.NewObjectID().Hex()
	domainDatabase := client.Database("emissary_apptest_" + suffix)

	server := &receiveAnnounceServer{
		common: client.Database("emissary_apptest_common_" + suffix),
		queue:  queue.New(queue.WithBufferSize(1024)),
	}

	domain := config.Domain{
		Hostname:      "example.com",
		ConnectString: receiveAnnounceConnection,
		DatabaseName:  domainDatabase.Name(),
	}

	factory, err := service.NewFactory(server, domain, "", nil, nil, nil, nil, nil, afero.NewMemMapFs(), afero.NewMemMapFs(), afero.NewMemMapFs(), nil, nil)
	require.NoError(t, err)

	server.factory = factory

	t.Cleanup(func() {
		factory.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = domainDatabase.Drop(ctx) // A leftover test database is harmless
		_ = server.common.Drop(ctx)
		_ = client.Disconnect(ctx)
	})

	// The session's context carries a spool, as a request's transaction does, so published tasks wait in it
	tasks := postcommit.NewTasks()
	ctx, cancel := context.WithCancel(postcommit.WithContext(context.Background(), tasks))
	t.Cleanup(cancel)

	session, err := factory.Server().Session(ctx)
	require.NoError(t, err)

	return Context{factory: factory, session: session, senderID: receiveAnnounceRelay}, domainDatabase, tasks
}

// insertAcceptedRelay stores a Relay that accepted this domain's Follow, without the Follow that Save would send
func insertAcceptedRelay(t *testing.T, database *mongo.Database, actorURL string) {

	t.Helper()

	_, err := database.Collection("Relay").InsertOne(context.Background(), bson.M{
		"_id":        primitive.NewObjectID(),
		"actorUrl":   actorURL,
		"stateId":    model.RelayStateAccepted,
		"deleteDate": 0,
	})

	require.NoError(t, err)
}

// newRelayAnnounce returns an Announce that receiveAnnounceRelay signed for itself, of a post on another server
func newRelayAnnounce() streams.Document {
	return streams.NewDocument(mapof.Any{
		vocab.PropertyID:     receiveAnnounceRelay + "#announce-" + primitive.NewObjectID().Hex(),
		vocab.PropertyType:   vocab.ActivityTypeAnnounce,
		vocab.PropertyActor:  receiveAnnounceRelay,
		vocab.PropertyObject: "https://remote.social/notes/1",
	}, streams.WithClient(streams.NewNilClient()))
}

// sharedInboxTasks returns the shared-inbox tasks waiting in a spool
func sharedInboxTasks(tasks *postcommit.Tasks) []queue.Task {

	result := make([]queue.Task, 0, 1)

	for _, task := range tasks.Drain() {
		if task.Name == service.TaskReceiveSharedInbox {
			result = append(result, task)
		}
	}

	return result
}

/******************************************
 * Announce from a relay
 ******************************************/

// TestReceiveAnnounce_FromRelay verifies that an Announce a relay signs for itself, from no TagRelay,
// is queued with the posts the relay forwards
func TestReceiveAnnounce_FromRelay(t *testing.T) {

	t.Run("an accepted relay's Announce is queued", func(t *testing.T) {

		routerContext, database, tasks := newReceiveAnnounceContext(t)
		insertAcceptedRelay(t, database, receiveAnnounceRelay)

		require.NoError(t, inboxRouter.Handle(routerContext, newRelayAnnounce()))

		queued := sharedInboxTasks(tasks)
		require.Len(t, queued, 1)
		require.Equal(t, receiveAnnounceRelay, queued[0].Arguments.GetString("sender"))
	})

	t.Run("an Announce from a relay this domain does not follow is dropped", func(t *testing.T) {

		routerContext, _, tasks := newReceiveAnnounceContext(t)

		require.NoError(t, inboxRouter.Handle(routerContext, newRelayAnnounce()))
		require.Empty(t, sharedInboxTasks(tasks))
	})
}
