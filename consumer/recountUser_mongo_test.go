package consumer

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/benpate/data"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/turbine/queue_mongo"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// bridgeActorURL is the ActivityPub address of the actor that Bridgy Fed's Bluesky handle names
const bridgeActorURL = "https://bsky.brid.gy/bsky.brid.gy"

// bridgeHandle is the handle that the User service follows and blocks
const bridgeHandle = "@bsky.brid.gy@bsky.brid.gy"

// recountFixture is a domain on the local replica set, with a queue that stores its tasks and never
// runs them
type recountFixture struct {
	deleteFixture
	common *mongo.Database
}

// newRecountFixture returns a recountFixture, or skips the test when no replica set is reachable
func newRecountFixture(t *testing.T) recountFixture {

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

	server.queue = queue.New(queue.WithStorage(queue_mongo.New(common, 16, 1)))

	domain := config.Domain{
		Hostname:      "localhost",
		ConnectString: deleteTestConnection,
		DatabaseName:  domainDatabase,
		MasterKey:     config.NewMasterKey(), // Seals the signing key that a profile Update needs
	}

	// Saving a User reads the default Theme and the outbox Template, which may both be missing
	templates := service.NewTemplate(service.NewFilesystem(nil), nil, nil, nil, nil, nil, nil)
	themes := service.NewTheme(templates, nil, nil)

	factory, err := service.NewFactory(server, domain, "", nil, nil, templates, &themes, nil, afero.NewMemMapFs(), afero.NewMemMapFs(), afero.NewMemMapFs(), nil, nil)
	require.NoError(t, err)

	server.factory = factory

	ctx, cancel := context.WithCancel(context.Background())

	t.Cleanup(func() {
		cancel()
		factory.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.Database(domainDatabase).Drop(ctx) // A leftover test database is harmless
		_ = common.Drop(ctx)
		_ = client.Disconnect(ctx)
	})

	session, err := factory.Server().Session(ctx)
	require.NoError(t, err)

	fixture := recountFixture{deleteFixture: deleteFixture{factory: factory, session: session}, common: common}

	// Building an index conflicts with a transaction on the same collection, so wait for the domain
	// to finish starting.  The relay catalog is the last thing it writes.
	require.Eventually(t, func() bool {
		relays, err := session.Collection("Relay").Count(exp.All())
		return (err == nil) && (relays > 0)
	}, 60*time.Second, 50*time.Millisecond, "the domain finishes starting")

	return fixture
}

// transact runs the callback inside a transaction on the domain's database, and returns the number
// of times it ran.  The deadline turns an endless conflict into a failure.
func (fixture recountFixture) transact(t *testing.T, callback func(session data.Session) error) (int, error) {

	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	attempts := 0

	_, err := fixture.factory.WithTransaction(ctx, func(session data.Session) (any, error) {
		attempts++
		return nil, callback(session)
	})

	return attempts, err
}

// saveUser stores a public User
func (fixture recountFixture) saveUser(t *testing.T, username string) model.User {

	t.Helper()

	user := model.NewUser()
	user.Username = username
	user.DisplayName = username
	user.EmailAddress = username + "@example.com"
	user.ProfileURL = "http://localhost/@" + user.UserID.Hex() // Unique, as every stored User's is
	user.IsPublic = true
	fixture.save(t, "User", &user)
	return user
}

// loadUser returns a User as it is stored, deleted or not
func (fixture recountFixture) loadUser(t *testing.T, userID primitive.ObjectID) model.User {

	t.Helper()

	user := model.NewUser()
	require.NoError(t, fixture.session.Collection("User").Load(exp.Equal("_id", userID), &user))
	return user
}

// saveRelationships stores the given number of Followers, Followings, and Rules for one User
func (fixture recountFixture) saveRelationships(t *testing.T, userID primitive.ObjectID, followers int, followings int, rules int) {

	t.Helper()

	for index := range followers {
		fixture.saveFollower(t, userID, index)
	}

	for index := range followings {
		following := model.NewFollowing()
		following.UserID = userID
		following.URL = fmt.Sprintf("https://remote.example/followings/%d", index)
		following.ProfileURL = following.URL
		fixture.save(t, "Following", &following)
	}

	for index := range rules {
		rule := model.NewRule()
		rule.UserID = userID
		rule.Type = model.RuleTypeActor
		rule.Action = model.RuleActionBlock
		rule.Trigger = fmt.Sprintf("https://remote.example/blocked/%d", index)
		rule.MatchKey = model.RuleMatchKey(rule.Type, rule.Trigger)
		fixture.save(t, "Rule", &rule)
	}
}

// saveFollower stores one Follower of a User, without counting it
func (fixture recountFixture) saveFollower(t *testing.T, userID primitive.ObjectID, index int) {

	t.Helper()

	follower := model.NewFollower()
	follower.ParentID = userID
	follower.ParentType = model.FollowerTypeUser
	follower.Actor.ProfileURL = fmt.Sprintf("https://remote.example/followers/%d", index)
	fixture.save(t, "Follower", &follower)
}

// count returns how many live records a User has in a collection
func (fixture recountFixture) count(t *testing.T, collection string, field string, userID primitive.ObjectID) int64 {

	t.Helper()

	result, err := fixture.session.Collection(collection).Count(exp.Equal(field, userID).AndEqual("deleteDate", 0))
	require.NoError(t, err)
	return result
}

// recount runs the RecountUser task for one User, through the wrapper that the Consumer uses
func (fixture recountFixture) recount(userID string) queue.Result {
	return fixture.runInTransaction(func(factory *service.Factory, session data.Session) queue.Result {
		return RecountUser(factory, session, mapof.Any{"userId": userID})
	})
}

// recountsQueued returns how many recounts of one User are waiting in the queue
func (fixture recountFixture) recountsQueued(t *testing.T, userID primitive.ObjectID) int64 {

	t.Helper()

	filter := bson.M{"signature": service.RecountUserSignature(userID)}
	result, err := fixture.common.Collection(queue_mongo.CollectionQueue).CountDocuments(context.Background(), filter)
	require.NoError(t, err)
	return result
}

// TestUserDelete_InTransaction confirms that the whole of User.Delete commits on its first attempt,
// however many Followers, Followings, and Rules the User has
func TestUserDelete_InTransaction(t *testing.T) {

	fixture := newRecountFixture(t)
	other := fixture.saveUser(t, "bob")
	fixture.saveRelationships(t, other.UserID, 1, 1, 1)

	check := func(username string, followers int, followings int, rules int) func(*testing.T) {

		return func(t *testing.T) {

			user := fixture.saveUser(t, username)
			fixture.saveRelationships(t, user.UserID, followers, followings, rules)

			// The request loads the User inside its transaction, as POST /@me/delete does
			attempts, err := fixture.transact(t, func(session data.Session) error {

				loaded := model.NewUser()
				if err := fixture.factory.User().LoadByID(session, user.UserID, &loaded); err != nil {
					return err
				}

				return fixture.factory.User().Delete(session, &loaded, "Deleted by User")
			})

			require.NoError(t, err)
			require.Equal(t, 1, attempts, "nothing outside the transaction conflicts with it")

			// The User and everything they owned is gone
			require.NotZero(t, fixture.loadUser(t, user.UserID).DeleteDate)
			require.Zero(t, fixture.count(t, "Follower", "parentId", user.UserID))
			require.Zero(t, fixture.count(t, "Following", "userId", user.UserID))
			require.Zero(t, fixture.count(t, "Rule", "userId", user.UserID))

			// Another User's account is untouched
			require.Zero(t, fixture.loadUser(t, other.UserID).DeleteDate)
			require.EqualValues(t, 1, fixture.count(t, "Follower", "parentId", other.UserID))
			require.EqualValues(t, 1, fixture.count(t, "Following", "userId", other.UserID))
			require.EqualValues(t, 1, fixture.count(t, "Rule", "userId", other.UserID))

			// The recount finds the User deleted, and changes nothing
			deleted := fixture.loadUser(t, user.UserID)
			require.Equal(t, queue.ResultStatusSuccess, fixture.recount(user.UserID.Hex()).Status)
			require.Equal(t, deleted, fixture.loadUser(t, user.UserID))
		}
	}

	t.Run("nothing owned", check("alice", 0, 0, 0))
	t.Run("followers", check("carol", 3, 0, 0))
	t.Run("followings", check("dave", 0, 3, 0))
	t.Run("rules", check("erin", 0, 0, 3))
	t.Run("many of each", check("frank", 25, 25, 25))
}

// TestDeleteOwnedRecords_RecountsOnce confirms that a User who moves away, and so keeps their
// profile, has every count corrected by one recount, whichever records they had
func TestDeleteOwnedRecords_RecountsOnce(t *testing.T) {

	fixture := newRecountFixture(t)

	check := func(username string, followers int, followings int, rules int) func(*testing.T) {

		return func(t *testing.T) {

			user := fixture.saveUser(t, username)
			user.FollowerCount, user.FollowingCount, user.RuleCount = followers, followings, rules
			fixture.save(t, "User", &user)
			fixture.saveRelationships(t, user.UserID, followers, followings, rules)

			recounts := 0

			attempts, err := fixture.transact(t, func(session data.Session) error {

				if err := fixture.factory.User().DeleteOwnedRecords(session, user.UserID, "moved"); err != nil {
					return err
				}

				// Count the waiting tasks, then put them back
				spool := postcommit.From(session.Context())

				for _, task := range spool.Drain() {
					if task.Name == service.TaskRecountUser {
						recounts++
					}
					spool.Add(task)
				}

				return nil
			})

			require.NoError(t, err)
			require.Equal(t, 1, attempts)
			require.Equal(t, 1, recounts, "one recount, not one for each record")
			require.EqualValues(t, 1, fixture.recountsQueued(t, user.UserID))

			require.Equal(t, queue.ResultStatusSuccess, fixture.recount(user.UserID.Hex()).Status)

			stored := fixture.loadUser(t, user.UserID)
			require.Zero(t, stored.DeleteDate)
			require.Zero(t, stored.FollowerCount)
			require.Zero(t, stored.FollowingCount)
			require.Zero(t, stored.RuleCount)
		}
	}

	t.Run("followers", check("alice", 3, 0, 0))
	t.Run("followings", check("bob", 0, 3, 0))
	t.Run("rules", check("carol", 0, 0, 3))
	t.Run("all three", check("dave", 3, 3, 3))
}

// TestUserSave_BlueskyBridge confirms that leaving and re-joining the Bluesky bridge each commit on
// the first attempt, with the counts corrected afterward
func TestUserSave_BlueskyBridge(t *testing.T) {

	fixture := newRecountFixture(t)

	// RULE: Both addresses must come from the cache, so that no request leaves this machine
	fixture.saveBridgeActor(t)

	// Switch on the domain's Bluesky connection
	connection := model.NewConnection()
	connection.ProviderID = model.ConnectionProviderBluesky
	connection.Type = "bridge"
	domain := model.NewWritableDomain()
	require.NoError(t, fixture.factory.Domain().Load(fixture.session, &domain))
	domain.Connections[model.ConnectionProviderBluesky] = connection
	require.NoError(t, fixture.factory.Domain().Save(fixture.session, &domain, "Fixture"))

	user := fixture.saveUser(t, "alice")

	// setBridge changes the setting as the settings page does, and returns the User after a recount
	setBridge := func(enabled bool) model.User {

		started := time.Now()

		attempts, err := fixture.transact(t, func(session data.Session) error {

			loaded := model.NewUser()
			if err := fixture.factory.User().LoadByID(session, user.UserID, &loaded); err != nil {
				return err
			}

			loaded.IsBridgeBluesky.Set(enabled)
			return fixture.factory.User().Save(session, &loaded, "Changed the bridge")
		})

		require.NoError(t, err)
		require.Equal(t, 1, attempts, "nothing outside the transaction conflicts with it")
		require.Less(t, time.Since(started), 10*time.Second, "the change does not wait for itself")

		require.Equal(t, queue.ResultStatusSuccess, fixture.recount(user.UserID.Hex()).Status)
		return fixture.loadUser(t, user.UserID)
	}

	// Joining follows the bridge
	stored := setBridge(true)
	require.Equal(t, 1, stored.FollowingCount)
	require.Equal(t, 0, stored.RuleCount)

	// Leaving unfollows and blocks it
	stored = setBridge(false)
	require.Equal(t, 0, stored.FollowingCount)
	require.Equal(t, 1, stored.RuleCount)

	// Joining again unblocks and follows it
	stored = setBridge(true)
	require.Equal(t, 1, stored.FollowingCount)
	require.Equal(t, 0, stored.RuleCount)
}

// saveBridgeActor caches the Bluesky bridge's actor under its handle and its URL, and fails the test
// unless both load from the cache alone
func (fixture recountFixture) saveBridgeActor(t *testing.T) {

	t.Helper()

	session, err := fixture.factory.CommonDatabase().Session(context.Background())
	require.NoError(t, err)

	value := ascache.NewValue()
	value.URLs = append(value.URLs, bridgeActorURL, bridgeHandle)
	value.Received = time.Now().Unix()
	value.Expires = time.Now().Add(time.Hour).Unix()
	value.Revalidates = value.Expires
	value.Object = mapof.Any{
		"id":                bridgeActorURL,
		"type":              "Service",
		"preferredUsername": "bsky.brid.gy",
		"inbox":             bridgeActorURL + "/inbox",
	}
	require.NoError(t, session.Collection("Document").Save(&value, "Fixture"))

	for _, address := range []string{bridgeActorURL, bridgeHandle} {
		_, err := fixture.factory.ActivityStream().AppClient().Load(address, ascache.WithCacheOnly())
		require.NoError(t, err, address)
	}
}

// TestRecountUser verifies what the task writes, and what it leaves alone
func TestRecountUser(t *testing.T) {

	fixture := newRecountFixture(t)

	t.Run("stores all three counts, and no other field", func(t *testing.T) {

		user := fixture.saveUser(t, "alice")
		user.FollowerCount, user.FollowingCount, user.RuleCount = 99, 99, 99
		fixture.save(t, "User", &user)
		fixture.saveRelationships(t, user.UserID, 2, 3, 4)

		expected := fixture.loadUser(t, user.UserID)
		expected.FollowerCount, expected.FollowingCount, expected.RuleCount = 2, 3, 4

		require.Equal(t, queue.ResultStatusSuccess, fixture.recount(user.UserID.Hex()).Status)
		require.Equal(t, expected, fixture.loadUser(t, user.UserID))
	})

	t.Run("does not create a User who is gone", func(t *testing.T) {

		userID := primitive.NewObjectID()
		fixture.saveRelationships(t, userID, 2, 0, 0)

		require.Equal(t, queue.ResultStatusSuccess, fixture.recount(userID.Hex()).Status)
		require.Zero(t, fixture.count(t, "User", "_id", userID))
	})

	t.Run("fails for good on a malformed ID", func(t *testing.T) {

		require.Equal(t, queue.ResultStatusFailure, fixture.recount("not-an-id").Status)
		require.Equal(t, queue.ResultStatusFailure, fixture.recount("").Status)
	})
}

// TestRecountUser_Merges confirms that waiting recounts of one User merge into one, and that a follow
// committed while a recount runs can still queue the next
func TestRecountUser_Merges(t *testing.T) {

	fixture := newRecountFixture(t)
	user := fixture.saveUser(t, "alice")

	// queueRecounts asks for the given number of recounts, each in its own transaction
	queueRecounts := func(total int) {
		for range total {
			_, err := fixture.transact(t, func(session data.Session) error {
				fixture.factory.User().QueueRecount(session, user.UserID)
				return nil
			})
			require.NoError(t, err)
		}
	}

	queueRecounts(5)
	require.EqualValues(t, 1, fixture.recountsQueued(t, user.UserID))

	// A running task keeps its row, so it must release the signature itself
	require.Equal(t, queue.ResultStatusSuccess, fixture.recount(user.UserID.Hex()).Status)
	require.Zero(t, fixture.recountsQueued(t, user.UserID))

	queueRecounts(1)
	require.EqualValues(t, 1, fixture.recountsQueued(t, user.UserID))
}

// TestRecountUser_Concurrent follows one User from many transactions at once, with a recount after
// each, and requires that every follow commits first time and the last count is right
func TestRecountUser_Concurrent(t *testing.T) {

	const total = 20

	fixture := newRecountFixture(t)
	user := fixture.saveUser(t, "popular")

	type outcome struct {
		attempts int
		err      error
		recount  queue.Result
	}

	outcomes := make(chan outcome, total)

	var group sync.WaitGroup

	for index := range total {
		group.Go(func() {

			result := outcome{}

			_, result.err = fixture.factory.WithTransaction(context.Background(), func(session data.Session) (any, error) {
				result.attempts++
				follower := model.NewFollower()
				follower.ParentID = user.UserID
				follower.ParentType = model.FollowerTypeUser
				follower.Method = model.FollowerMethodActivityPub
				follower.StateID = model.FollowerStateActive
				follower.Actor.ProfileURL = fmt.Sprintf("https://remote.example/followers/%d", index)
				return nil, fixture.factory.Follower().Save(session, &follower, "Followed")
			})

			// Two servers can run two recounts of one User at the same time
			result.recount = fixture.recount(user.UserID.Hex())
			outcomes <- result
		})
	}

	group.Wait()
	close(outcomes)

	for result := range outcomes {
		require.NoError(t, result.err)
		require.Equal(t, 1, result.attempts, "follows of one User do not conflict")
		require.Equal(t, queue.ResultStatusSuccess, result.recount.Status)
	}

	require.Equal(t, total, fixture.loadUser(t, user.UserID).FollowerCount)
}
