package consumer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/benpate/data"
	"github.com/benpate/exp"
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

// databaseServer is a domainServer whose one domain, and the common database, are real databases
type databaseServer struct {
	*domainServer
	common *mongo.Database
}

// CommonDatabase implements the ServerFactory interface
func (server *databaseServer) CommonDatabase() *mongo.Database { return server.common }

// deleteFixture is a domain on the local replica set, with a session and the remote URLs the tests name
type deleteFixture struct {
	factory *service.Factory
	session data.Session
}

// newDeleteFixture returns a domain with its own database, and a common database, on the local replica set
func newDeleteFixture(t *testing.T) deleteFixture {

	t.Helper()

	mongotest.RequireReplicaSet(t, deleteTestConnection)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(deleteTestConnection))
	require.NoError(t, err)

	suffix := primitive.NewObjectID().Hex()
	common := client.Database("emissary_consumertest_common_" + suffix)
	domainDatabase := "emissary_consumertest_" + suffix

	server := &databaseServer{
		domainServer: &domainServer{carpool: clients.NewCarpool()},
		common:       common,
	}

	server.queue = queue.New(queue.WithBufferSize(1024), queue.WithPreProcessor(func(task *queue.Task) error {
		server.recorded = append(server.recorded, *task)
		return nil
	}))

	// A local hostname lets the domain fetch from a test origin on this machine
	domain := config.Domain{
		Hostname:      "localhost",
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
		_ = common.Drop(ctx)
		_ = client.Disconnect(ctx)
	})

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	session, err := factory.Server().Session(ctx)
	require.NoError(t, err)

	return deleteFixture{factory: factory, session: session}
}

// save writes one fixture record to the domain's database
func (fixture deleteFixture) save(t *testing.T, collection string, record data.Object) {
	t.Helper()
	require.NoError(t, fixture.session.Collection(collection).Save(record, "Fixture"))
}

// saveCached writes one cached copy of a remote document to the common database
func (fixture deleteFixture) saveCached(t *testing.T, document mapof.Any) {

	t.Helper()

	session, err := fixture.factory.CommonDatabase().Session(context.Background())
	require.NoError(t, err)

	value := ascache.NewValue()
	value.URLs = sliceof.String{document.GetString("id")}
	value.Object = document
	require.NoError(t, session.Collection("Document").Save(&value, "Fixture"))
}

// runInTransaction runs a Delete task inside a transaction on the domain's database, through the
// wrapper that WithSession uses, so the shared cache is read through another client's session context
func (fixture deleteFixture) runInTransaction(task func(*service.Factory, data.Session) queue.Result) queue.Result {
	return withTransactionResult(fixture.factory.WithTransaction, func(session data.Session) queue.Result {
		return task(fixture.factory, session)
	})
}

// isCached returns TRUE if the common database has any copy of a URL
func (fixture deleteFixture) isCached(t *testing.T, url string) bool {

	t.Helper()

	copies, err := fixture.factory.ActivityStream().CachedCopies(context.Background(), url)
	require.NoError(t, err)
	return len(copies) > 0
}

// TestReceiveActivityPubDeleteObject_Verified verifies that an owner's verified Delete removes every
// record that names the object, and that a Delete from anyone else removes nothing
func TestReceiveActivityPubDeleteObject_Verified(t *testing.T) {

	const authorURL = "https://remote.social/users/alice"
	const objectURL = "https://remote.social/notes/1"

	// newObjectFixture stores the object in the cache, a news item, a Notification, and a Collection item
	newObjectFixture := func(t *testing.T) deleteFixture {

		fixture := newDeleteFixture(t)
		fixture.saveCached(t, mapof.Any{"id": objectURL, "type": "Note", "attributedTo": authorURL})

		newsItem := model.NewNewsItem()
		newsItem.UserID = primitive.NewObjectID()
		newsItem.URL = objectURL
		fixture.save(t, "NewsFeed", &newsItem)

		notification := model.NewNotification()
		notification.UserID = primitive.NewObjectID()
		notification.ObjectURL = objectURL
		fixture.save(t, "Notification", &notification)

		collectionItem := model.NewCollectionItem()
		collectionItem.URI = objectURL
		fixture.save(t, "CollectionItem", &collectionItem)

		return fixture
	}

	// requireStored checks every record the fixture made
	requireStored := func(t *testing.T, fixture deleteFixture, expected bool) {

		require.Equal(t, expected, fixture.isCached(t, objectURL), "cached copy")

		found, err := fixture.factory.NewsFeed().HasURL(fixture.session, objectURL)
		require.NoError(t, err)
		require.Equal(t, expected, found, "news item")

		found, err = fixture.factory.Notification().HasObjectURL(fixture.session, objectURL)
		require.NoError(t, err)
		require.Equal(t, expected, found, "notification")

		found, err = fixture.factory.CollectionItem().HasURI(fixture.session, objectURL)
		require.NoError(t, err)
		require.Equal(t, expected, found, "collection item")
	}

	run := func(fixture deleteFixture, actorID string) queue.Result {
		args := mapof.Any{"actorId": actorID, "objectId": objectURL, "verified": true}
		return fixture.runInTransaction(func(factory *service.Factory, session data.Session) queue.Result {
			return ReceiveActivityPubDeleteObject(factory, session, args, false)
		})
	}

	t.Run("the author removes everything", func(t *testing.T) {
		fixture := newObjectFixture(t)
		require.Equal(t, queue.ResultStatusSuccess, run(fixture, authorURL).Status)
		requireStored(t, fixture, false)
	})

	t.Run("another account on the same server removes nothing", func(t *testing.T) {
		fixture := newObjectFixture(t)
		require.Equal(t, queue.ResultStatusSuccess, run(fixture, "https://remote.social/users/mallory").Status)
		requireStored(t, fixture, true)
	})

	t.Run("an account on another server removes nothing", func(t *testing.T) {
		fixture := newObjectFixture(t)
		require.Equal(t, queue.ResultStatusSuccess, run(fixture, "https://evil.social/users/alice").Status)
		requireStored(t, fixture, true)
	})
}

// TestReceiveActivityPubDeleteAccount_Verified verifies that an account's verified Delete of itself
// removes its Followers, marks its Followings GONE without their posts, and drops its cached actor
func TestReceiveActivityPubDeleteAccount_Verified(t *testing.T) {

	const actorURL = "https://remote.social/users/alice"

	fixture := newDeleteFixture(t)
	fixture.saveCached(t, mapof.Any{"id": actorURL, "type": "Person"})

	// The account follows a User here, and another User follows it
	follower := model.NewFollower()
	follower.ParentType = model.FollowerTypeUser
	follower.ParentID = primitive.NewObjectID()
	follower.Method = model.FollowerMethodActivityPub
	follower.Actor.ProfileURL = actorURL
	fixture.save(t, "Follower", &follower)

	following := model.NewFollowing()
	following.UserID = primitive.NewObjectID()
	following.ProfileURL = actorURL
	following.Status = model.FollowingStatusSuccess
	fixture.save(t, "Following", &following)

	newsItem := model.NewNewsItem()
	newsItem.UserID = following.UserID
	newsItem.Origin.FollowingID = following.FollowingID
	newsItem.URL = "https://remote.social/notes/1"
	fixture.save(t, "NewsFeed", &newsItem)

	// Remove the account
	args := mapof.Any{"actorId": actorURL, "verified": true}
	result := fixture.runInTransaction(func(factory *service.Factory, session data.Session) queue.Result {
		return ReceiveActivityPubDeleteAccount(factory, session, args, false)
	})
	require.Equal(t, queue.ResultStatusSuccess, result.Status, result.Error)

	// Its Follower is gone
	found, err := fixture.factory.Follower().HasActor(fixture.session, actorURL)
	require.NoError(t, err)
	require.False(t, found)

	// Its Following stays, marked GONE, and its posts are gone
	reloaded := model.NewFollowing()
	require.NoError(t, fixture.factory.Following().Load(fixture.session, exp.Equal("_id", following.FollowingID), &reloaded))
	require.Equal(t, model.FollowingStatusGone, reloaded.Status)

	found, err = fixture.factory.NewsFeed().HasURL(fixture.session, newsItem.URL)
	require.NoError(t, err)
	require.False(t, found)

	// Its cached actor is gone
	require.False(t, fixture.isCached(t, actorURL))
}

// TestReceiveActivityPubDeleteObject_Unverified verifies that an unverified Delete removes the object
// only when its own server says that it is gone
func TestReceiveActivityPubDeleteObject_Unverified(t *testing.T) {

	tests := []struct {
		name          string
		status        int
		finalAttempt  bool
		expectResult  string
		expectRemoved bool
	}{
		{name: "a 404 removes it", status: http.StatusNotFound, expectResult: queue.ResultStatusSuccess, expectRemoved: true},
		{name: "a 410 removes it", status: http.StatusGone, expectResult: queue.ResultStatusSuccess, expectRemoved: true},
		{name: "a live post keeps it", status: http.StatusOK, expectResult: queue.ResultStatusSuccess},
		{name: "a 403 keeps a post", status: http.StatusForbidden, expectResult: queue.ResultStatusSuccess},
		{name: "a 500 is retried", status: http.StatusInternalServerError, expectResult: queue.ResultStatusError},
		{name: "a 500 on the final attempt keeps it", status: http.StatusInternalServerError, finalAttempt: true, expectResult: queue.ResultStatusSuccess},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {

			// The object's own server answers every request with the test's status
			origin := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/activity+json")
				writer.WriteHeader(test.status)
				_, _ = writer.Write([]byte(`{"id":"http://` + request.Host + request.URL.Path + `","type":"Note","attributedTo":"http://` + request.Host + `/users/alice"}`))
			}))
			t.Cleanup(origin.Close)

			objectURL := origin.URL + "/notes/1"
			fixture := newDeleteFixture(t)

			newsItem := model.NewNewsItem()
			newsItem.UserID = primitive.NewObjectID()
			newsItem.URL = objectURL
			fixture.save(t, "NewsFeed", &newsItem)

			args := mapof.Any{"actorId": origin.URL + "/users/alice", "objectId": objectURL, "verified": false}
			result := fixture.runInTransaction(func(factory *service.Factory, session data.Session) queue.Result {
				return ReceiveActivityPubDeleteObject(factory, session, args, test.finalAttempt)
			})
			require.Equal(t, test.expectResult, result.Status, result.Error)

			found, err := fixture.factory.NewsFeed().HasURL(fixture.session, objectURL)
			require.NoError(t, err)
			require.Equal(t, test.expectRemoved, !found)
		})
	}
}

// TestReceiveActivityPubDeleteAccount_Unverified verifies that an unverified Delete removes an account
// only when its own server says that it is gone or suspended
func TestReceiveActivityPubDeleteAccount_Unverified(t *testing.T) {

	tests := []struct {
		name          string
		status        int
		expectRemoved bool
	}{
		{name: "a 404 removes it", status: http.StatusNotFound, expectRemoved: true},
		{name: "a 403 removes an account", status: http.StatusForbidden, expectRemoved: true},
		{name: "a live account keeps it", status: http.StatusOK},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {

			// The account's own server answers every request with the test's status
			origin := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/activity+json")
				writer.WriteHeader(test.status)
				_, _ = writer.Write([]byte(`{"id":"http://` + request.Host + request.URL.Path + `","type":"Person"}`))
			}))
			t.Cleanup(origin.Close)

			actorURL := origin.URL + "/users/alice"
			fixture := newDeleteFixture(t)

			// A hidden User's follow would sign as that User; the account task signs as the application
			following := model.NewFollowing()
			following.UserID = primitive.NewObjectID()
			following.ProfileURL = actorURL
			following.Status = model.FollowingStatusSuccess
			fixture.save(t, "Following", &following)

			args := mapof.Any{"actorId": actorURL, "verified": false}
			result := fixture.runInTransaction(func(factory *service.Factory, session data.Session) queue.Result {
				return ReceiveActivityPubDeleteAccount(factory, session, args, false)
			})
			require.Equal(t, queue.ResultStatusSuccess, result.Status, result.Error)

			reloaded := model.NewFollowing()
			require.NoError(t, fixture.factory.Following().Load(fixture.session, exp.Equal("_id", following.FollowingID), &reloaded))
			require.Equal(t, test.expectRemoved, reloaded.Status == model.FollowingStatusGone)
		})
	}
}

// TestReceiveActivityPubDelete_MissingArguments verifies that a task with nothing to name fails
// before it reads anything
func TestReceiveActivityPubDelete_MissingArguments(t *testing.T) {

	server := newDomainServer(t)

	result := ReceiveActivityPubDeleteAccount(server.factory, nil, mapof.Any{"verified": true}, false)
	require.Equal(t, queue.ResultStatusFailure, result.Status)

	result = ReceiveActivityPubDeleteObject(server.factory, nil, mapof.Any{"actorId": "https://remote.social/users/alice"}, false)
	require.Equal(t, queue.ResultStatusFailure, result.Status)
}
