package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/derp"
	"github.com/benpate/digital-dome/dome"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// These tests run the signin lockout against the local replica set, because its account rules
// depend on the collation that the User lookups and the folded count apply (BUG-005917).

// lockoutFixture is a signin service on a throwaway database that holds one User, alice
type lockoutFixture struct {
	service  SterankoSigninService
	server   data.Server
	database *mongo.Database
	alice    model.User
	notices  *atomic.Int32 // lockout notices the service has sent
	noticeTo *sync.Map     // UserIDs the notices were sent to
}

// newLockoutFixture returns a lockoutFixture, or skips the test when no replica set is reachable
func newLockoutFixture(t *testing.T) lockoutFixture {

	t.Helper()

	database := newDomainTestDatabase(t)
	server := mongodb.NewServer(database)

	result := lockoutFixture{
		server:   server,
		database: database,
		notices:  &atomic.Int32{},
		noticeTo: &sync.Map{},
	}

	result.service = newLockoutService(t, server, result.notices, result.noticeTo)

	// Store alice directly, because User.Save needs the whole factory
	session, err := server.Session(context.Background())
	require.NoError(t, err)

	result.alice = model.NewUser()
	result.alice.Username = "alice"
	result.alice.EmailAddress = "alice@example.com"
	require.NoError(t, session.Collection("User").Save(&result.alice, "test"))

	return result
}

// newLockoutService returns a signin service on the provided server that counts its notices
func newLockoutService(t *testing.T, server data.Server, notices *atomic.Int32, noticeTo *sync.Map) SterankoSigninService {

	t.Helper()

	userService := NewUser()
	testDome := dome.New(dome.RemoteAddr)
	t.Cleanup(testDome.Close)

	return SterankoSigninService{
		userService: &userService,
		server:      server,
		digitalDome: func() *dome.Dome { return testDome },
		clientIP:    dome.RemoteAddr,
		sendLockoutNotice: func(_ data.Session, userID primitive.ObjectID) {
			notices.Add(1)
			noticeTo.Store(userID, true)
		},
	}
}

// fail makes count attempts under the login, each with a wrong password, as steranko does
func (fixture lockoutFixture) fail(t *testing.T, login string, count int) {

	t.Helper()

	for attempt := range count {
		require.False(t, fixture.service.IsSigninLocked(nil, login), "attempt %d as %q", attempt+1, login)
		fixture.service.SigninFailure(nil, login)
	}
}

// attemptCount returns the number of stored attempts, of every key
func (fixture lockoutFixture) attemptCount(t *testing.T) int64 {

	t.Helper()

	count, err := fixture.database.Collection("SigninAttempt").CountDocuments(context.Background(), map[string]any{})
	require.NoError(t, err)
	return count
}

// TestSigninLockout_UsernameLocksEverySpelling verifies that every spelling of a username shares one counter,
// and that the email address keeps a counter of its own
func TestSigninLockout_UsernameLocksEverySpelling(t *testing.T) {

	fixture := newLockoutFixture(t)
	fixture.fail(t, "alice", signinLockoutThreshold)

	for _, spelling := range []string{"alice", "Alice", "ALICE", "ａｌｉｃｅ", "al\u00adice"} {
		require.True(t, fixture.service.IsSigninLocked(nil, spelling), "%q is locked", spelling)
	}

	require.False(t, fixture.service.IsSigninLocked(nil, "alice@example.com"), "a username lock reveals nothing about the email address")
}

// TestSigninLockout_EmailLocksEverySpelling verifies that every spelling of an email address shares one counter,
// and that the username keeps a counter of its own
func TestSigninLockout_EmailLocksEverySpelling(t *testing.T) {

	fixture := newLockoutFixture(t)
	fixture.fail(t, "alice@example.com", signinLockoutThreshold)

	for _, spelling := range []string{"alice@example.com", "Alice@Example.COM", "ａｌｉｃｅ@example.com", "al\u00adice@example.com"} {
		require.True(t, fixture.service.IsSigninLocked(nil, spelling), "%q is locked", spelling)
	}

	require.False(t, fixture.service.IsSigninLocked(nil, "alice"), "an email lock reveals nothing about the username")
}

// TestSigninLockout_UnknownLoginLocksEverySpelling verifies that a login naming no User locks the same way,
// so a lock is no sign that an account exists
func TestSigninLockout_UnknownLoginLocksEverySpelling(t *testing.T) {

	fixture := newLockoutFixture(t)
	fixture.fail(t, "nobody", signinLockoutThreshold)

	for _, spelling := range []string{"nobody", "NOBODY", "ｎｏｂｏｄｙ", "no\u00adbody"} {
		require.True(t, fixture.service.IsSigninLocked(nil, spelling), "%q is locked", spelling)
	}

	require.False(t, fixture.service.IsSigninLocked(nil, "somebody"))
}

// TestSigninLockout_SuccessClearsBothCounters verifies that signing in under any spelling clears the
// username counter and the email counter
func TestSigninLockout_SuccessClearsBothCounters(t *testing.T) {

	fixture := newLockoutFixture(t)
	fixture.fail(t, "alice", signinLockoutThreshold-1)
	fixture.fail(t, "Alice@Example.COM", signinLockoutThreshold-1)

	// A correct password under a third spelling
	require.False(t, fixture.service.IsSigninLocked(nil, "ALICE"))
	fixture.service.SigninSuccess(nil, "ALICE")

	require.Zero(t, fixture.attemptCount(t))
}

// TestSigninLockout_ResetClearsBothCounters verifies that a password reset unlocks the username and email address
func TestSigninLockout_ResetClearsBothCounters(t *testing.T) {

	fixture := newLockoutFixture(t)
	fixture.fail(t, "alice", signinLockoutThreshold)
	fixture.fail(t, "alice@example.com", signinLockoutThreshold)

	require.NoError(t, fixture.service.ClearSigninAttempts(context.Background(), &fixture.alice))

	require.False(t, fixture.service.IsSigninLocked(nil, "Alice"))
	require.False(t, fixture.service.IsSigninLocked(nil, "ALICE@example.com"))
}

// TestSigninLockout_NoticeOncePerWindow verifies that a lock emails its owner once, however many
// attempts it refuses, and through the email address as well as the username
func TestSigninLockout_NoticeOncePerWindow(t *testing.T) {

	fixture := newLockoutFixture(t)
	fixture.fail(t, "alice@example.com", signinLockoutThreshold)

	var wait sync.WaitGroup
	for range 8 {
		wait.Go(func() {
			fixture.service.IsSigninLocked(nil, "ALICE@EXAMPLE.COM")
		})
	}
	wait.Wait()

	// A second lock, under the username, inside the same window sends nothing more
	fixture.fail(t, "alice", signinLockoutThreshold)
	require.True(t, fixture.service.IsSigninLocked(nil, "alice"))

	require.Equal(t, int32(1), fixture.notices.Load())
	_, sentToAlice := fixture.noticeTo.Load(fixture.alice.UserID)
	require.True(t, sentToAlice)

	// A login that names no User emails no one
	fixture.fail(t, "nobody", signinLockoutThreshold)
	require.True(t, fixture.service.IsSigninLocked(nil, "nobody"))
	require.Equal(t, int32(1), fixture.notices.Load())
}

// TestSigninLockout_NoticeOnTheLockingFailure verifies that the failure that locks an account emails its
// owner, and that the refusals after it send nothing more (BUG-004373)
func TestSigninLockout_NoticeOnTheLockingFailure(t *testing.T) {

	fixture := newLockoutFixture(t)

	fixture.fail(t, "alice", signinLockoutThreshold-1)
	require.Zero(t, fixture.notices.Load(), "an open account sends no notice")

	fixture.fail(t, "alice", 1)
	require.Equal(t, int32(1), fixture.notices.Load(), "the locking failure sends the notice")

	for range 3 {
		require.True(t, fixture.service.IsSigninLocked(nil, "alice"))
	}

	require.Equal(t, int32(1), fixture.notices.Load(), "a refusal sends nothing more")
}

// TestSigninLockout_BurstAcrossTwoServers verifies that a burst of parallel guesses, split between two
// servers that share only the database, and the guesses after it, test exactly the threshold per window
func TestSigninLockout_BurstAcrossTwoServers(t *testing.T) {

	fixture := newLockoutFixture(t)

	// A second server, with its own client, on the same database
	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(domainTestConnection))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(context.Background()) }) // A connection left open ends with the test binary

	secondServer := mongodb.NewServer(client.Database(fixture.database.Name()))
	services := []SterankoSigninService{
		fixture.service,
		newLockoutService(t, secondServer, fixture.notices, fixture.noticeTo),
	}

	var tested atomic.Int32
	var wait sync.WaitGroup

	for index := range 80 {
		service := services[index%2]
		wait.Go(func() {
			if !service.IsSigninLocked(nil, "alice") {
				tested.Add(1)
				service.SigninFailure(nil, "alice")
			}
		})
	}

	wait.Wait()

	// The burst tested no more than the threshold, and each refused attempt removed its own row.
	// A burst may test none, when every attempt is stored before any of them counts.
	burst := int(tested.Load())
	require.LessOrEqual(t, burst, signinLockoutThreshold)
	require.Equal(t, int64(burst), fixture.attemptCount(t), "every stored attempt is a tested password")

	// The rest of the window's guesses are still there, and not one more
	fixture.fail(t, "ALICE", signinLockoutThreshold-burst)
	require.True(t, fixture.service.IsSigninLocked(nil, "alice"))

	// Both servers saw the locking failure, and only one emailed the owner
	require.Equal(t, int32(1), fixture.notices.Load())
}

// TestSigninLockout_AttemptSurvivesTheTransaction verifies that an attempt made while the request's
// transaction is open is visible at once, and is kept when that transaction rolls back
func TestSigninLockout_AttemptSurvivesTheTransaction(t *testing.T) {

	fixture := newLockoutFixture(t)

	_, err := fixture.server.WithTransaction(context.Background(), func(data.Session) (any, error) {

		request := httptest.NewRequest(http.MethodPost, "/signin", nil)
		require.False(t, fixture.service.IsSigninLocked(request, "alice"))
		fixture.service.SigninFailure(request, "alice")

		// Another server sees the attempt before the request commits
		require.Equal(t, int64(1), fixture.attemptCount(t))

		return nil, derp.Internal("test", "roll the request back")
	})

	require.Error(t, err)
	require.Equal(t, int64(1), fixture.attemptCount(t), "the rollback keeps the attempt")
}

// TestSigninLockout_AgesOut verifies that attempts outside the window neither count nor survive the next attempt
func TestSigninLockout_AgesOut(t *testing.T) {

	fixture := newLockoutFixture(t)

	// Store a full window's worth of attempts from long ago
	session, err := fixture.server.Session(context.Background())
	require.NoError(t, err)

	for range signinLockoutThreshold {
		attempt := model.NewSigninAttempt("user:"+fixture.alice.UserID.Hex(), "alice", "", "")
		require.NoError(t, session.Collection("SigninAttempt").Save(&attempt, "test"))
	}

	old := time.Now().Add(-signinLockoutWindow - time.Minute).UnixMilli()
	_, err = fixture.database.Collection("SigninAttempt").UpdateMany(context.Background(), map[string]any{}, map[string]any{"$set": map[string]any{"createDate": old}})
	require.NoError(t, err)

	require.False(t, fixture.service.IsSigninLocked(nil, "alice"))
	require.Equal(t, int64(1), fixture.attemptCount(t))

	count, err := session.Collection("SigninAttempt").Count(exp.Equal("key", "user:"+fixture.alice.UserID.Hex()))
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
}
