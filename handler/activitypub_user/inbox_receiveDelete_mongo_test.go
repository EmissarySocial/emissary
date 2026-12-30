package activitypub_user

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
	"github.com/benpate/derp"
	"github.com/benpate/digital-dome/dome"
	"github.com/benpate/exp"
	"github.com/benpate/floodgate"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// receiveDeleteConnection is the local replica set that these tests run against
const receiveDeleteConnection = "mongodb://localhost:27017/?directConnection=true"

// receiveDeleteActor is the remote account that sends every Delete below
const receiveDeleteActor = "https://remote.social/users/alice"

// receiveDeletePost is the remote post that the Deletes below name
const receiveDeletePost = "https://remote.social/notes/1"

/******************************************
 * A domain on the local replica set
 ******************************************/

// receiveDeleteServer is a server factory whose one domain, and the common database, are real databases
type receiveDeleteServer struct {
	factory *service.Factory
	common  *mongo.Database
	queue   *queue.Queue
}

// ByHostname implements service.ServerFactory, resolving every hostname to the one domain
func (server *receiveDeleteServer) ByHostname(string) (*service.Factory, error) {
	return server.factory, nil
}

// Email implements service.ServerFactory; this domain sends no email
func (server *receiveDeleteServer) Email() *service.ServerEmail { return nil }

// ClientIP implements service.ServerFactory
func (server *receiveDeleteServer) ClientIP(*http.Request) string { return "" }

// Hostname implements service.ServerFactory
func (server *receiveDeleteServer) Hostname(*http.Request) string { return "example.com" }

// DigitalDome implements service.ServerFactory; this domain has no firewall
func (server *receiveDeleteServer) DigitalDome() *dome.Dome { return nil }

// Carpool implements service.ServerFactory
func (server *receiveDeleteServer) Carpool() *clients.Carpool { return clients.NewCarpool() }

// Queue implements service.ServerFactory
func (server *receiveDeleteServer) Queue() *queue.Queue { return server.queue }

// CommonDatabase implements service.ServerFactory
func (server *receiveDeleteServer) CommonDatabase() *mongo.Database { return server.common }

// Floodgate implements service.ServerFactory, returning a Gate with no records
func (server *receiveDeleteServer) Floodgate() floodgate.Gate {
	return floodgate.New(floodgate.NewMemoryStore())
}

// ReviveHost implements service.ServerFactory, and revives nothing
func (server *receiveDeleteServer) ReviveHost(string) {}

// newReceiveDeleteContext returns an inbox Context for a User on a domain of its own, and the spool
// that holds the tasks it publishes
func newReceiveDeleteContext(t *testing.T) (Context, *postcommit.Tasks) {

	t.Helper()

	mongotest.RequireReplicaSet(t, receiveDeleteConnection)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(receiveDeleteConnection))
	require.NoError(t, err)

	suffix := primitive.NewObjectID().Hex()
	domainDatabase := "emissary_usertest_" + suffix

	server := &receiveDeleteServer{
		common: client.Database("emissary_usertest_common_" + suffix),
		queue:  queue.New(queue.WithBufferSize(1024)),
	}

	domain := config.Domain{
		Hostname:      "example.com",
		ConnectString: receiveDeleteConnection,
		DatabaseName:  domainDatabase,
	}

	factory, err := service.NewFactory(server, domain, "", nil, nil, nil, nil, nil, afero.NewMemMapFs(), afero.NewMemMapFs(), afero.NewMemMapFs(), nil, nil)
	require.NoError(t, err)

	server.factory = factory

	t.Cleanup(func() {
		factory.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.Database(domainDatabase).Drop(ctx) // A leftover test database is harmless
		_ = server.common.Drop(ctx)
		_ = client.Disconnect(ctx)
	})

	// The session's context carries a spool, as a request's transaction does, so published tasks wait in it
	tasks := postcommit.NewTasks()
	ctx, cancel := context.WithCancel(postcommit.WithContext(context.Background(), tasks))
	t.Cleanup(cancel)

	session, err := factory.Server().Session(ctx)
	require.NoError(t, err)

	user := model.NewUser()
	user.UserID = primitive.NewObjectID()

	return Context{factory: factory, session: session, user: &user}, tasks
}

// countingClient is a streams.Client that counts its fetches and finds nothing
type countingClient struct {
	loads int
}

// SetRootClient implements streams.Client
func (client *countingClient) SetRootClient(streams.Client) {}

// Save implements streams.Client, and keeps nothing
func (client *countingClient) Save(streams.Document) error { return nil }

// Delete implements streams.Client, and removes nothing
func (client *countingClient) Delete(string) error { return nil }

// Load implements streams.Client, answering every URL with 404
func (client *countingClient) Load(url string, _ ...any) (streams.Document, error) {
	client.loads++
	return streams.NilDocument(), derp.NotFound("countingClient.Load", "Not found", url)
}

// newReceivedDelete returns a Delete by receiveDeleteActor of the provided object, read through client
func newReceivedDelete(object any, client streams.Client) streams.Document {
	return streams.NewDocument(mapof.Any{
		vocab.PropertyID:     receiveDeleteActor + "#delete-" + primitive.NewObjectID().Hex(),
		vocab.PropertyType:   vocab.ActivityTypeDelete,
		vocab.PropertyActor:  receiveDeleteActor,
		vocab.PropertyObject: object,
	}, streams.WithClient(client))
}

// storedDeletes returns the Deletes stored in the context's User's inbox
func storedDeletes(t *testing.T, routerContext Context) []model.InboxActivity {

	t.Helper()

	criteria := exp.Equal("userId", routerContext.user.UserID).AndEqual("activityType", vocab.ActivityTypeDelete)
	rows, err := routerContext.factory.Inbox().Query(routerContext.session, criteria)
	require.NoError(t, err)
	return rows
}

// deleteTasks returns the Delete tasks waiting in a spool, leaving out the realtime updates a save publishes
func deleteTasks(tasks *postcommit.Tasks) []queue.Task {

	result := make([]queue.Task, 0, 1)

	for _, task := range tasks.Drain() {
		if (task.Name == service.TaskReceiveDeleteAccount) || (task.Name == service.TaskReceiveDeleteObject) {
			result = append(result, task)
		}
	}

	return result
}

/******************************************
 * inbox_ReceiveDelete
 ******************************************/

// TestInboxReceiveDelete verifies that a Delete is stored and queued without loading its object,
// and that a Delete of a reaction, or any other activity, is left for the router
func TestInboxReceiveDelete(t *testing.T) {

	t.Run("anything else continues to the router", func(t *testing.T) {

		routerContext, tasks := newReceiveDeleteContext(t)
		create := streams.NewDocument(mapof.Any{
			vocab.PropertyType:   vocab.ActivityTypeCreate,
			vocab.PropertyActor:  receiveDeleteActor,
			vocab.PropertyObject: receiveDeletePost,
		})

		statusCode, err := inbox_ReceiveDelete(routerContext, create, model.RuleDisposition{})
		require.NoError(t, err)
		require.Zero(t, statusCode)
		require.Empty(t, tasks.Drain())
	})

	t.Run("a Delete of an inline Like continues to the router", func(t *testing.T) {

		routerContext, tasks := newReceiveDeleteContext(t)
		like := mapof.Any{
			vocab.PropertyID:     receiveDeleteActor + "#likes/1",
			vocab.PropertyType:   vocab.ActivityTypeLike,
			vocab.PropertyActor:  receiveDeleteActor,
			vocab.PropertyObject: "https://example.com/posts/1",
		}

		statusCode, err := inbox_ReceiveDelete(routerContext, newReceivedDelete(like, &countingClient{}), model.RuleDisposition{})
		require.NoError(t, err)
		require.Zero(t, statusCode)
		require.Empty(t, storedDeletes(t, routerContext))
		require.Empty(t, deleteTasks(tasks))
	})

	t.Run("a Delete of a post is stored and queued, and its notifications wait for the task", func(t *testing.T) {

		routerContext, tasks := newReceiveDeleteContext(t)

		notification := model.NewNotification()
		notification.UserID = routerContext.user.UserID
		notification.ObjectURL = receiveDeletePost
		require.NoError(t, routerContext.session.Collection("Notification").Save(&notification, "Fixture"))

		tombstone := mapof.Any{vocab.PropertyID: receiveDeletePost, vocab.PropertyType: vocab.ObjectTypeTombstone}
		statusCode, err := inbox_ReceiveDelete(routerContext, newReceivedDelete(tombstone, &countingClient{}), model.RuleDisposition{})
		require.NoError(t, err)
		require.Equal(t, http.StatusAccepted, statusCode)

		rows := storedDeletes(t, routerContext)
		require.Len(t, rows, 1)
		require.Equal(t, receiveDeletePost, rows[0].ObjectID)

		queued := deleteTasks(tasks)
		require.Len(t, queued, 1)
		require.Equal(t, service.TaskReceiveDeleteObject, queued[0].Name)
		require.Equal(t, true, queued[0].Arguments["verified"])

		kept, err := routerContext.factory.Notification().HasObjectURL(routerContext.session, receiveDeletePost)
		require.NoError(t, err)
		require.True(t, kept, "only the queued task removes notifications, after it checks the signer")
	})

	t.Run("an account's Delete of itself is stored and queued without a fetch", func(t *testing.T) {

		routerContext, tasks := newReceiveDeleteContext(t)
		client := &countingClient{}

		statusCode, err := inbox_ReceiveDelete(routerContext, newReceivedDelete(receiveDeleteActor, client), model.RuleDisposition{})
		require.NoError(t, err)
		require.Equal(t, http.StatusAccepted, statusCode)
		require.Zero(t, client.loads, "the deleted account must not be fetched")

		rows := storedDeletes(t, routerContext)
		require.Len(t, rows, 1)
		require.Equal(t, receiveDeleteActor, rows[0].ObjectID)

		queued := deleteTasks(tasks)
		require.Len(t, queued, 1)
		require.Equal(t, service.TaskReceiveDeleteAccount, queued[0].Name)
	})
}
