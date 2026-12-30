package activitypub

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/validator"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/digital-dome/dome"
	"github.com/benpate/exp"
	"github.com/benpate/floodgate"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/turbine/queue"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// deleteTestConnection is the local replica set that these tests run against
const deleteTestConnection = "mongodb://localhost:27017/?directConnection=true"

// deleteTestActor is the remote account that sends every Delete below
const deleteTestActor = "https://remote.social/users/alice"

// deleteTestObject is the remote post that the Deletes below name
const deleteTestObject = "https://remote.social/notes/1"

/******************************************
 * A domain on the local replica set
 ******************************************/

// testServer is a server factory whose one domain, and the common database, are real databases
type testServer struct {
	factory *service.Factory
	common  *mongo.Database
	queue   *queue.Queue
}

// ByHostname implements service.ServerFactory, resolving every hostname to the one domain
func (server *testServer) ByHostname(string) (*service.Factory, error) { return server.factory, nil }

// Email implements service.ServerFactory; this domain sends no email
func (server *testServer) Email() *service.ServerEmail { return nil }

// ClientIP implements service.ServerFactory
func (server *testServer) ClientIP(*http.Request) string { return "" }

// Hostname implements service.ServerFactory
func (server *testServer) Hostname(*http.Request) string { return "example.com" }

// DigitalDome implements service.ServerFactory; this domain has no firewall
func (server *testServer) DigitalDome() *dome.Dome { return nil }

// Carpool implements service.ServerFactory
func (server *testServer) Carpool() *clients.Carpool { return clients.NewCarpool() }

// Queue implements service.ServerFactory
func (server *testServer) Queue() *queue.Queue { return server.queue }

// CommonDatabase implements service.ServerFactory
func (server *testServer) CommonDatabase() *mongo.Database { return server.common }

// Floodgate implements service.ServerFactory, returning a Gate with no records
func (server *testServer) Floodgate() floodgate.Gate {
	return floodgate.New(floodgate.NewMemoryStore())
}

// ReviveHost implements service.ServerFactory, and revives nothing
func (server *testServer) ReviveHost(string) {}

// deleteFixture is a domain on the local replica set, and a session whose context spools published tasks
type deleteFixture struct {
	factory *service.Factory
	session data.Session
	tasks   *postcommit.Tasks
}

// newDeleteFixture returns a domain with its own database, and a common database, on the local replica set
func newDeleteFixture(t *testing.T) deleteFixture {

	t.Helper()

	mongotest.RequireReplicaSet(t, deleteTestConnection)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(deleteTestConnection))
	require.NoError(t, err)

	suffix := primitive.NewObjectID().Hex()
	domainDatabase := "emissary_handlertest_" + suffix

	server := &testServer{
		common: client.Database("emissary_handlertest_common_" + suffix),
		queue:  queue.New(queue.WithBufferSize(1024)),
	}

	domain := config.Domain{
		Hostname:      "example.com",
		ConnectString: deleteTestConnection,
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

	return deleteFixture{factory: factory, session: session, tasks: tasks}
}

// save writes one fixture record to the domain's database
func (fixture deleteFixture) save(t *testing.T, collection string, record data.Object) {
	t.Helper()
	require.NoError(t, fixture.session.Collection(collection).Save(record, "Fixture"))
}

// saveCached writes one cached copy of a remote URL to the common database
func (fixture deleteFixture) saveCached(t *testing.T, url string, actorID primitive.ObjectID) {

	t.Helper()

	session, err := fixture.factory.CommonDatabase().Session(context.Background())
	require.NoError(t, err)

	value := ascache.NewValue()
	value.URLs = sliceof.String{url}
	value.ActorID = actorID
	value.Object = mapof.Any{"id": url, "type": "Note"}
	require.NoError(t, session.Collection("Document").Save(&value, "Fixture"))
}

// newDelete returns a Delete of the provided object, sent by deleteTestActor
func newDelete(objectID string) *streams.Document {
	document := streams.NewDocument(mapof.Any{
		vocab.PropertyID:     deleteTestActor + "#delete",
		vocab.PropertyType:   vocab.ActivityTypeDelete,
		vocab.PropertyActor:  deleteTestActor,
		vocab.PropertyObject: objectID,
	})
	return &document
}

/******************************************
 * DeleteRelevance
 ******************************************/

// TestDeleteRelevance_Account verifies that an account's Delete of itself matters only to its
// Followers and Followings
func TestDeleteRelevance_Account(t *testing.T) {

	t.Run("an unknown account is dropped", func(t *testing.T) {
		fixture := newDeleteFixture(t)
		result := NewDeleteRelevance(fixture.factory, fixture.session, primitive.NilObjectID).Validate(nil, newDelete(deleteTestActor))
		require.Equal(t, validator.ResultAccepted, result)
	})

	t.Run("an account that follows someone here is checked", func(t *testing.T) {
		fixture := newDeleteFixture(t)

		follower := model.NewFollower()
		follower.Actor.ProfileURL = deleteTestActor
		fixture.save(t, "Follower", &follower)

		result := NewDeleteRelevance(fixture.factory, fixture.session, primitive.NilObjectID).Validate(nil, newDelete(deleteTestActor))
		require.Equal(t, validator.ResultUnknown, result)
	})

	t.Run("an account that someone here follows is checked", func(t *testing.T) {
		fixture := newDeleteFixture(t)

		following := model.NewFollowing()
		following.ProfileURL = deleteTestActor
		fixture.save(t, "Following", &following)

		result := NewDeleteRelevance(fixture.factory, fixture.session, primitive.NilObjectID).Validate(nil, newDelete(deleteTestActor))
		require.Equal(t, validator.ResultUnknown, result)
	})
}

// TestDeleteRelevance_Object verifies that a Delete of an object matters to every place that stores it
func TestDeleteRelevance_Object(t *testing.T) {

	userID := primitive.NewObjectID()

	tests := []struct {
		name     string
		userID   primitive.ObjectID
		store    func(t *testing.T, fixture deleteFixture)
		expected validator.Result
	}{
		{
			name:     "an object nobody here stores is dropped",
			store:    func(*testing.T, deleteFixture) {},
			expected: validator.ResultAccepted,
		},
		{
			name: "a news item",
			store: func(t *testing.T, fixture deleteFixture) {
				newsItem := model.NewNewsItem()
				newsItem.URL = deleteTestObject
				fixture.save(t, "NewsFeed", &newsItem)
			},
			expected: validator.ResultUnknown,
		},
		{
			name: "a Notification",
			store: func(t *testing.T, fixture deleteFixture) {
				notification := model.NewNotification()
				notification.ObjectURL = deleteTestObject
				fixture.save(t, "Notification", &notification)
			},
			expected: validator.ResultUnknown,
		},
		{
			name: "a Collection item",
			store: func(t *testing.T, fixture deleteFixture) {
				collectionItem := model.NewCollectionItem()
				collectionItem.URI = deleteTestObject
				fixture.save(t, "CollectionItem", &collectionItem)
			},
			expected: validator.ResultUnknown,
		},
		{
			name: "a Stream's announce",
			store: func(t *testing.T, fixture deleteFixture) {
				outboxItem := model.NewOutboxItem()
				outboxItem.ActorType = model.ActorTypeStream
				outboxItem.ActorID = primitive.NewObjectID()
				outboxItem.ObjectID = deleteTestObject
				fixture.save(t, "OutboxItem", &outboxItem)
			},
			expected: validator.ResultUnknown,
		},
		{
			name:   "a direct message in this inbox",
			userID: userID,
			store: func(t *testing.T, fixture deleteFixture) {
				inboxActivity := model.NewInboxActivity()
				inboxActivity.UserID = userID
				inboxActivity.ObjectID = deleteTestObject
				inboxActivity.IsDirect = true
				fixture.save(t, "Inbox", &inboxActivity)
			},
			expected: validator.ResultUnknown,
		},
		{
			name: "a direct message, at an inbox with no User",
			store: func(t *testing.T, fixture deleteFixture) {
				inboxActivity := model.NewInboxActivity()
				inboxActivity.UserID = userID
				inboxActivity.ObjectID = deleteTestObject
				inboxActivity.IsDirect = true
				fixture.save(t, "Inbox", &inboxActivity)
			},
			expected: validator.ResultAccepted,
		},
		{
			name: "the copy cached for everyone",
			store: func(t *testing.T, fixture deleteFixture) {
				fixture.saveCached(t, deleteTestObject, primitive.NilObjectID)
			},
			expected: validator.ResultUnknown,
		},
		{
			name: "a private copy for a User on this Domain",
			store: func(t *testing.T, fixture deleteFixture) {
				user := model.NewUser()
				fixture.save(t, "User", &user)
				fixture.saveCached(t, deleteTestObject, user.UserID)
			},
			expected: validator.ResultUnknown,
		},
		{
			name: "a private copy for a User on another Domain",
			store: func(t *testing.T, fixture deleteFixture) {
				fixture.saveCached(t, deleteTestObject, primitive.NewObjectID())
			},
			expected: validator.ResultAccepted,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newDeleteFixture(t)
			test.store(t, fixture)

			result := NewDeleteRelevance(fixture.factory, fixture.session, test.userID).Validate(nil, newDelete(deleteTestObject))
			require.Equal(t, test.expected, result, "on a plain session")

			result = fixture.validateInTransaction(t, test.userID, newDelete(deleteTestObject))
			require.Equal(t, test.expected, result, "inside a transaction")
		})
	}
}

// validateInTransaction runs DeleteRelevance inside a transaction on the domain's database, as every
// inbox POST does, so the shared cache is read through another client's session context
func (fixture deleteFixture) validateInTransaction(t *testing.T, userID primitive.ObjectID, document *streams.Document) validator.Result {

	t.Helper()

	result := validator.ResultUnknown

	_, err := fixture.factory.WithTransaction(context.Background(), func(session data.Session) (any, error) {
		result = NewDeleteRelevance(fixture.factory, session, userID).Validate(nil, document)
		return nil, nil
	})

	require.NoError(t, err)
	return result
}

// TestDeleteRelevance_Passes verifies that anything but a Delete, and a Delete with no Domain to
// search, is left to the signature check, and that a Delete of nothing is dropped
func TestDeleteRelevance_Passes(t *testing.T) {

	create := streams.NewDocument(mapof.Any{vocab.PropertyType: vocab.ActivityTypeCreate, vocab.PropertyActor: deleteTestActor, vocab.PropertyObject: deleteTestObject})

	require.Equal(t, validator.ResultUnknown, NewDeleteRelevance(nil, nil, primitive.NilObjectID).Validate(nil, &create))
	require.Equal(t, validator.ResultUnknown, NewDeleteRelevance(nil, nil, primitive.NilObjectID).Validate(nil, newDelete(deleteTestObject)))

	fixture := newDeleteFixture(t)
	nothing := streams.NewDocument(mapof.Any{vocab.PropertyType: vocab.ActivityTypeDelete, vocab.PropertyActor: deleteTestActor})
	require.Equal(t, validator.ResultAccepted, NewDeleteRelevance(fixture.factory, fixture.session, primitive.NilObjectID).Validate(nil, &nothing))
}

// failingSession is a session whose every collection fails to query
type failingSession struct {
	data.Session
}

// Collection returns a collection whose Query always fails
func (session failingSession) Collection(name string) data.Collection {
	return failingCollection{Collection: session.Session.Collection(name)}
}

// failingCollection is a collection whose Query always fails
type failingCollection struct {
	data.Collection
}

// Query always fails
func (collection failingCollection) Query(any, exp.Expression, ...option.Option) error {
	return derp.Internal("activitypub.failingCollection.Query", "The database is on fire")
}

// TestDeleteRelevance_RefusesWhenUnreadable verifies that a Delete whose records cannot be read is
// refused, so its sender retries it
func TestDeleteRelevance_RefusesWhenUnreadable(t *testing.T) {

	fixture := newDeleteFixture(t)
	session := failingSession{Session: fixture.session}

	require.Equal(t, validator.ResultInvalid, NewDeleteRelevance(fixture.factory, session, primitive.NilObjectID).Validate(nil, newDelete(deleteTestObject)))
	require.Equal(t, validator.ResultInvalid, NewDeleteRelevance(fixture.factory, session, primitive.NilObjectID).Validate(nil, newDelete(deleteTestActor)))
}

/******************************************
 * DeleteFallback, queueDelete, and ReceiveDelete
 ******************************************/

// TestDeleteFallback verifies that a Delete that reaches the fallback is accepted, with an unverified
// task, and that anything else is left alone
func TestDeleteFallback(t *testing.T) {

	fixture := newDeleteFixture(t)
	fallback := NewDeleteFallback(fixture.factory, fixture.session)

	create := streams.NewDocument(mapof.Any{vocab.PropertyType: vocab.ActivityTypeCreate, vocab.PropertyActor: deleteTestActor, vocab.PropertyObject: deleteTestObject})
	require.Equal(t, validator.ResultUnknown, fallback.Validate(nil, &create))
	require.Empty(t, fixture.tasks.Drain())

	require.Equal(t, validator.ResultAccepted, fallback.Validate(nil, newDelete(deleteTestObject)))

	tasks := fixture.tasks.Drain()
	require.Len(t, tasks, 1)
	require.Equal(t, service.TaskReceiveDeleteObject, tasks[0].Name)
	require.Equal(t, false, tasks[0].Arguments["verified"])

	// Without a Domain, nothing is queued and the chain refuses the Delete
	require.Equal(t, validator.ResultUnknown, NewDeleteFallback(nil, nil).Validate(nil, newDelete(deleteTestObject)))
}

// TestQueueDelete verifies which task a Delete publishes, with what arguments, and when
func TestQueueDelete(t *testing.T) {

	fixture := newDeleteFixture(t)

	t.Run("an account's Delete of itself waits an hour", func(t *testing.T) {

		before := time.Now()
		queueDelete(fixture.factory, fixture.session, *newDelete(deleteTestActor), true)

		tasks := fixture.tasks.Drain()
		require.Len(t, tasks, 1)
		require.Equal(t, service.TaskReceiveDeleteAccount, tasks[0].Name)
		require.Equal(t, mapof.Any{"hostname": "example.com", "actorId": deleteTestActor, "verified": true}, tasks[0].Arguments)
		require.Equal(t, service.TaskReceiveDeleteAccount+":example.com:"+deleteTestActor, tasks[0].Signature)
		require.GreaterOrEqual(t, tasks[0].StartDate, before.Add(time.Hour).Unix())
	})

	t.Run("any other Delete runs at once", func(t *testing.T) {

		queueDelete(fixture.factory, fixture.session, *newDelete(deleteTestObject), false)

		tasks := fixture.tasks.Drain()
		require.Len(t, tasks, 1)
		require.Equal(t, service.TaskReceiveDeleteObject, tasks[0].Name)
		require.Equal(t, mapof.Any{"hostname": "example.com", "actorId": deleteTestActor, "objectId": deleteTestObject, "verified": false}, tasks[0].Arguments)
		require.Equal(t, service.TaskReceiveDeleteObject+":example.com:"+deleteTestObject, tasks[0].Signature)
		require.LessOrEqual(t, tasks[0].StartDate, time.Now().Unix())
	})

	t.Run("a Delete of nothing queues nothing", func(t *testing.T) {
		nothing := streams.NewDocument(mapof.Any{vocab.PropertyType: vocab.ActivityTypeDelete, vocab.PropertyActor: deleteTestActor})
		queueDelete(fixture.factory, fixture.session, nothing, true)
		require.Empty(t, fixture.tasks.Drain())
	})
}

// TestReceiveDelete verifies that a verified Delete is queued and answered 202, and that any other
// activity is left for the router
func TestReceiveDelete(t *testing.T) {

	fixture := newDeleteFixture(t)

	t.Run("a Delete is queued as verified", func(t *testing.T) {

		status := ReceiveDelete(fixture.factory, fixture.session, *newDelete(deleteTestObject))
		require.Equal(t, http.StatusAccepted, status)

		tasks := fixture.tasks.Drain()
		require.Len(t, tasks, 1)
		require.Equal(t, service.TaskReceiveDeleteObject, tasks[0].Name)
		require.Equal(t, true, tasks[0].Arguments["verified"])
	})

	t.Run("anything else continues to the router", func(t *testing.T) {

		create := streams.NewDocument(mapof.Any{
			vocab.PropertyType:   vocab.ActivityTypeCreate,
			vocab.PropertyActor:  deleteTestActor,
			vocab.PropertyObject: deleteTestObject,
		})

		require.Zero(t, ReceiveDelete(fixture.factory, fixture.session, create))
		require.Empty(t, fixture.tasks.Drain())
	})
}

/******************************************
 * The whole chain
 ******************************************/

// TestReceiveRequest_DeleteChain verifies that an irrelevant Delete is dropped before its key is fetched,
// and that an unverifiable one is queued when relevant and refused otherwise.
func TestReceiveRequest_DeleteChain(t *testing.T) {

	const keyID = deleteTestActor + "#main-key"

	deleteBody := `{"id":"` + deleteTestActor + `#delete","type":"Delete","actor":"` + deleteTestActor + `","object":"` + deleteTestObject + `"}`
	createBody := `{"id":"` + deleteTestActor + `#create","type":"Create","actor":"` + deleteTestActor + `","object":"` + deleteTestObject + `"}`

	t.Run("an irrelevant Delete is dropped before its key is fetched", func(t *testing.T) {

		fixture := newDeleteFixture(t)
		keyFinder := &fakeKeyFinder{}

		received, err := receiveRequest(fixture.factory, fixture.session, signedRequest(keyID, deleteBody), streams.NewNilClient(), keyFinder, &fakeChecker{}, primitive.NilObjectID)

		require.NoError(t, err)
		require.Equal(t, http.StatusAccepted, received.StatusCode)
		require.False(t, keyFinder.called, "an irrelevant Delete must not fetch a key")
		require.Empty(t, fixture.tasks.Drain())
	})

	t.Run("a relevant Delete whose key is gone is queued unverified", func(t *testing.T) {

		fixture := newDeleteFixture(t)
		keyFinder := &fakeKeyFinder{}

		newsItem := model.NewNewsItem()
		newsItem.URL = deleteTestObject
		fixture.save(t, "NewsFeed", &newsItem)

		received, err := receiveRequest(fixture.factory, fixture.session, signedRequest(keyID, deleteBody), streams.NewNilClient(), keyFinder, &fakeChecker{}, primitive.NilObjectID)

		require.NoError(t, err)
		require.Equal(t, http.StatusAccepted, received.StatusCode)
		require.True(t, keyFinder.called)

		tasks := fixture.tasks.Drain()
		require.Len(t, tasks, 1)
		require.Equal(t, service.TaskReceiveDeleteObject, tasks[0].Name)
		require.Equal(t, false, tasks[0].Arguments["verified"])
	})

	t.Run("a Create whose key is gone is refused", func(t *testing.T) {

		fixture := newDeleteFixture(t)

		_, err := receiveRequest(fixture.factory, fixture.session, signedRequest(keyID, createBody), streams.NewNilClient(), &fakeKeyFinder{}, &fakeChecker{}, primitive.NilObjectID)

		require.True(t, derp.IsUnauthorized(err), "want Unauthorized, got %v", err)
		require.Empty(t, fixture.tasks.Drain())
	})
}
