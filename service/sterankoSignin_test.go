package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/digital-dome/dome"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests drive SterankoSigninService against a hand-built in-memory data.Collection,
// for logins that name no User. benpate/data-mock cannot match the `,inline` journal's
// "createDate", and neither fake models a collation, so the account rules are tested
// against the local replica set in sterankoSignin_mongo_test.go.

/******************************************
 * signinStore — an in-memory SigninAttempt collection that understands exactly
 * the queries the service issues
 ******************************************/

// signinStore is an in-memory data.Collection of SigninAttempts, used by the tests in this file
type signinStore struct {
	records   []*model.SigninAttempt
	countErr  error // when set, Count returns this error (to exercise fail-closed)
	saveErr   error // when set, Save returns this error (to exercise fail-closed)
	deleteErr error // when set, HardDelete returns this error (to exercise reporting)
}

// Context implements the interface, returning a background context
func (c *signinStore) Context() context.Context { return context.Background() }

// Count implements the data.Collection interface, matching the service's criteria byte for byte
func (c *signinStore) Count(criteria exp.Expression, _ ...option.Option) (int64, error) {

	if c.countErr != nil {
		return 0, c.countErr
	}

	var count int64
	for _, record := range c.records {
		if matchesAttempt(criteria, record) {
			count++
		}
	}
	return count, nil
}

// Save implements the data.Collection interface, storing a copy of the attempt
func (c *signinStore) Save(object data.Object, _ string) error {

	if c.saveErr != nil {
		return c.saveErr
	}

	attempt, ok := object.(*model.SigninAttempt)
	if !ok {
		return derp.Internal("test", "unexpected object type")
	}

	// Mimic the real data layer, which stamps CreateDate on insert.
	if attempt.CreateDate == 0 {
		attempt.CreateDate = time.Now().UnixMilli()
	}

	stored := *attempt
	c.records = append(c.records, &stored)
	return nil
}

// HardDelete implements the data.Collection interface, removing every matching attempt
func (c *signinStore) HardDelete(criteria exp.Expression) error {

	if c.deleteErr != nil {
		return c.deleteErr
	}

	kept := c.records[:0:0]
	for _, record := range c.records {
		if !matchesAttempt(criteria, record) {
			kept = append(kept, record)
		}
	}
	c.records = kept
	return nil
}

// Load implements the data.Collection interface. Unused by these tests.
func (c *signinStore) Load(exp.Expression, data.Object, ...option.Option) error {
	return derp.NotFound("test", "unused")
}

// Query implements the data.Collection interface. Unused by these tests.
func (c *signinStore) Query(any, exp.Expression, ...option.Option) error { return nil }

// Iterator implements the data.Collection interface. Unused by these tests.
func (c *signinStore) Iterator(exp.Expression, ...option.Option) (data.Iterator, error) {
	return nil, derp.NotFound("test", "unused")
}

// Delete implements the data.Collection interface. Unused by these tests.
func (c *signinStore) Delete(data.Object, string) error { return nil }

// keys returns the Key of every stored attempt, in order
func (c *signinStore) keys() []string {
	result := make([]string, 0, len(c.records))
	for _, record := range c.records {
		result = append(result, record.Key)
	}
	return result
}

// matchesAttempt evaluates the service's criteria against a single record. It supports
// Equal and In on "key", Equal on "_id", and GreaterThan/LessThan on "createDate"; any
// other field or operator conservatively counts as "no match".
func matchesAttempt(criteria exp.Expression, record *model.SigninAttempt) bool {

	return criteria.Match(func(predicate exp.Predicate) bool {
		switch predicate.Field {

		case "key":
			switch predicate.Operator {
			case exp.OperatorEqual:
				value, ok := predicate.Value.(string)
				return ok && record.Key == value
			case exp.OperatorIn:
				values, ok := predicate.Value.([]string)
				return ok && slices.Contains(values, record.Key)
			default:
				return false
			}

		case "_id":
			value, ok := predicate.Value.(primitive.ObjectID)
			return ok && predicate.Operator == exp.OperatorEqual && record.SigninAttemptID == value

		case "createDate":
			value, ok := predicate.Value.(int64)
			if !ok {
				return false
			}
			switch predicate.Operator {
			case exp.OperatorGreaterThan:
				return record.CreateDate > value
			case exp.OperatorLessThan:
				return record.CreateDate < value
			default:
				return false
			}

		default:
			return false
		}
	})
}

/******************************************
 * notFoundCollection — a data.Collection whose Load always misses, used for the
 * "User" collection so every login resolves to no User.
 ******************************************/

// notFoundCollection is a data.Collection whose every read reports NotFound
type notFoundCollection struct{}

// Context implements the interface, returning a background context
func (notFoundCollection) Context() context.Context { return context.Background() }

// Count implements the data.Collection interface. Unused by these tests.
func (notFoundCollection) Count(exp.Expression, ...option.Option) (int64, error) {
	return 0, nil
}

// Load implements the data.Collection interface, reporting NotFound for every read
func (notFoundCollection) Load(exp.Expression, data.Object, ...option.Option) error {
	return derp.NotFound("test", "no such user")
}

// Save implements the data.Collection interface. Unused by these tests.
func (notFoundCollection) Save(data.Object, string) error { return nil }

// Delete implements the data.Collection interface. Unused by these tests.
func (notFoundCollection) Delete(data.Object, string) error { return nil }

// HardDelete implements the data.Collection interface. Unused by these tests.
func (notFoundCollection) HardDelete(exp.Expression) error { return nil }

// Query implements the data.Collection interface. Unused by these tests.
func (notFoundCollection) Query(any, exp.Expression, ...option.Option) error { return nil }

// Iterator implements the data.Collection interface. Unused by these tests.
func (notFoundCollection) Iterator(exp.Expression, ...option.Option) (data.Iterator, error) {
	return nil, derp.NotFound("test", "unused")
}

// failingUserCollection is a "User" collection whose every read fails, as an unreachable database does
type failingUserCollection struct {
	notFoundCollection
}

// Load implements the data.Collection interface, failing every read
func (failingUserCollection) Load(exp.Expression, data.Object, ...option.Option) error {
	return derp.Internal("test", "database is down")
}

/******************************************
 * signinSession and signinServer — route "SigninAttempt" to the test store and
 * everything else (i.e. "User") to a NotFound collection.
 ******************************************/

// signinSession is a data.Session that routes "SigninAttempt" to the test store, and everything else to NotFound
type signinSession struct {
	store data.Collection
	users data.Collection // the "User" collection, or nil for one where every read misses
}

// Collection implements the data.Session interface, returning the store or a User collection
func (s signinSession) Collection(name string) data.Collection {
	if name == "SigninAttempt" {
		return s.store
	}
	if s.users != nil {
		return s.users
	}
	return notFoundCollection{}
}

// Context implements the interface, returning a background context
func (s signinSession) Context() context.Context { return context.Background() }

// Close implements the interface. The stub holds no resources to release.
func (s signinSession) Close() {}

// signinServer is a data.Server whose every session is a signinSession on the test store
type signinServer struct {
	store data.Collection
	users data.Collection // the "User" collection, or nil for one where every read misses
}

// Session implements the data.Server interface, returning a session on the test store
func (s signinServer) Session(context.Context) (data.Session, error) {
	return signinSession(s), nil
}

// WithTransaction implements the data.Server interface. Unused by these tests.
func (s signinServer) WithTransaction(context.Context, data.TransactionCallbackFunc) (any, error) {
	return nil, derp.Internal("test", "unused")
}

// newSigninService assembles a SterankoSigninService wired to the test store and
// a real (but empty) Dome, bypassing the factory-based constructor.
func newSigninService(store data.Collection) (SterankoSigninService, *dome.Dome) {

	userService := NewUser()
	testDome := dome.New(dome.RemoteAddr)

	service := SterankoSigninService{
		userService: &userService,
		server:      signinServer{store: store},
		digitalDome: func() *dome.Dome { return testDome },
		clientIP:    dome.RemoteAddr,
	}

	return service, testDome
}

// attemptAt builds a stored SigninAttempt for the given key, aged by the
// provided offset from now (a positive age means "in the past").
func attemptAt(key string, age time.Duration) *model.SigninAttempt {
	attempt := model.NewSigninAttempt(key, "typed-login", "1.2.3.4", "test-agent")
	attempt.CreateDate = time.Now().Add(-age).UnixMilli()
	return &attempt
}

// seedAttempts stores count attempts for the given key, each one minute old
func seedAttempts(store *signinStore, key string, count int) {
	for range count {
		store.records = append(store.records, attemptAt(key, time.Minute))
	}
}

// signinRequest builds the POST /signin request that the tests below submit
func signinRequest() *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/signin", nil)
	request.RemoteAddr = "5.6.7.8:9999"
	request.Header.Set("User-Agent", "attacker-agent")
	return request
}

/******************************************
 * IsSigninLocked
 ******************************************/

// TestSigninLocked_RecordsTheAttemptFirst verifies that the attempt is stored before the password is tested
func TestSigninLocked_RecordsTheAttemptFirst(t *testing.T) {

	store := &signinStore{}
	service, _ := newSigninService(store)

	require.False(t, service.IsSigninLocked(signinRequest(), "target@example.com"))

	require.Len(t, store.records, 1)
	require.Equal(t, "login:target@example.com", store.records[0].Key)
	require.Equal(t, "target@example.com", store.records[0].Username)
	require.Equal(t, "5.6.7.8", store.records[0].IPAddress) // resolved from RemoteAddr
	require.Equal(t, "attacker-agent", store.records[0].UserAgent)
}

// TestSigninLocked_TestsExactlyTheThreshold verifies that a login has exactly signinLockoutThreshold passwords tested
func TestSigninLocked_TestsExactlyTheThreshold(t *testing.T) {

	store := &signinStore{}
	service, testDome := newSigninService(store)
	t.Cleanup(testDome.Close)

	// Each attempt that is not locked has its password tested, and fails
	for attempt := range signinLockoutThreshold {
		require.False(t, service.IsSigninLocked(nil, "target"), "attempt %d", attempt+1)
		service.SigninFailure(nil, "target")
	}

	require.True(t, service.IsSigninLocked(nil, "target"), "the next attempt is refused")
	require.Len(t, store.records, signinLockoutThreshold)
}

// TestSigninLocked_UnderThresholdIsNotLocked verifies that fewer failures than the threshold leave a login unlocked
func TestSigninLocked_UnderThresholdIsNotLocked(t *testing.T) {

	store := &signinStore{}
	seedAttempts(store, "login:target@example.com", signinLockoutThreshold-1)

	service, _ := newSigninService(store)

	require.False(t, service.IsSigninLocked(signinRequest(), "target@example.com"))
	require.Len(t, store.records, signinLockoutThreshold)
}

// TestSigninLocked_AtThresholdIsLocked verifies that a login with the threshold already tested is refused
func TestSigninLocked_AtThresholdIsLocked(t *testing.T) {

	store := &signinStore{}
	seedAttempts(store, "login:target@example.com", signinLockoutThreshold)

	service, _ := newSigninService(store)

	require.True(t, service.IsSigninLocked(signinRequest(), "target@example.com"))
}

// TestSigninLocked_RefusedAttemptsDoNotCount verifies that a lock does not renew itself while it is hammered
func TestSigninLocked_RefusedAttemptsDoNotCount(t *testing.T) {

	store := &signinStore{}
	seedAttempts(store, "login:target", signinLockoutThreshold)

	service, testDome := newSigninService(store)
	t.Cleanup(testDome.Close)

	for range 20 {
		require.True(t, service.IsSigninLocked(nil, "target"))
	}

	require.Len(t, store.records, signinLockoutThreshold, "each refused attempt removes its own row")
}

// TestSigninLocked_PenalizesSourceIP verifies that repeated locked attempts get the source IP blocked
func TestSigninLocked_PenalizesSourceIP(t *testing.T) {

	store := &signinStore{}
	seedAttempts(store, "login:target@example.com", signinLockoutThreshold)

	service, testDome := newSigninService(store)
	t.Cleanup(testDome.Close)

	request := signinRequest()

	// Six locked hits push the source IP over the Dome's block threshold of 5
	for range 6 {
		require.True(t, service.IsSigninLocked(request, "target@example.com"))
	}

	require.NotNil(t, testDome.VerifyRequest(request), "repeated locked hits should block the source IP")
}

// TestSigninLocked_OldAttemptsAgeOut verifies that attempts older than the window neither count nor survive
func TestSigninLocked_OldAttemptsAgeOut(t *testing.T) {

	store := &signinStore{}
	for range signinLockoutThreshold * 3 {
		store.records = append(store.records, attemptAt("login:target@example.com", signinLockoutWindow+time.Minute))
	}

	service, _ := newSigninService(store)

	require.False(t, service.IsSigninLocked(signinRequest(), "target@example.com"))
	require.Len(t, store.records, 1, "expired attempts are pruned, and only the new one remains")
}

// TestSigninLocked_PruneLeavesOtherLoginsAlone verifies that pruning touches only the attempting login
func TestSigninLocked_PruneLeavesOtherLoginsAlone(t *testing.T) {

	store := &signinStore{}
	store.records = append(store.records, attemptAt("login:someone-else", signinLockoutWindow+time.Hour))

	service, _ := newSigninService(store)

	require.False(t, service.IsSigninLocked(nil, "target"))
	require.Equal(t, []string{"login:someone-else", "login:target"}, store.keys())
}

// TestSigninLocked_DifferentLoginIsIsolated verifies that flooding one login does not lock a different one
func TestSigninLocked_DifferentLoginIsIsolated(t *testing.T) {

	store := &signinStore{}
	seedAttempts(store, "login:victim@example.com", signinLockoutThreshold+5)

	service, _ := newSigninService(store)

	require.False(t, service.IsSigninLocked(signinRequest(), "someone-else@example.com"))
}

// TestSigninLocked_CountErrorFailsClosed verifies that a failed count locks the attempt and removes its row
func TestSigninLocked_CountErrorFailsClosed(t *testing.T) {

	store := &signinStore{countErr: derp.Internal("test", "database is down")}
	service, _ := newSigninService(store)

	require.True(t, service.IsSigninLocked(signinRequest(), "target@example.com"))
	require.Empty(t, store.records, "an attempt that was never tested does not count")
}

// TestSigninLocked_SaveErrorFailsClosed verifies that an attempt that cannot be recorded is refused
func TestSigninLocked_SaveErrorFailsClosed(t *testing.T) {

	store := &signinStore{saveErr: derp.Internal("test", "database is down")}
	service, _ := newSigninService(store)

	require.True(t, service.IsSigninLocked(signinRequest(), "target@example.com"))
}

// TestSigninLocked_NoServerFailsClosed verifies that a service with no database refuses rather than panics
func TestSigninLocked_NoServerFailsClosed(t *testing.T) {

	service, _ := newSigninService(&signinStore{})
	service.server = nil

	require.NotPanics(t, func() {
		require.True(t, service.IsSigninLocked(signinRequest(), "target"))
	})
}

// TestSigninLocked_ToleratesNilRequest verifies that a nil request records an attempt with no IP or agent
func TestSigninLocked_ToleratesNilRequest(t *testing.T) {

	store := &signinStore{}
	service, _ := newSigninService(store)

	require.NotPanics(t, func() {
		require.False(t, service.IsSigninLocked(nil, "target"))
	})

	require.Len(t, store.records, 1)
	require.Empty(t, store.records[0].IPAddress)
	require.Empty(t, store.records[0].UserAgent)
}

// TestSigninLocked_BlankLogin verifies that a blank login gets a counter of its own and no lookup
func TestSigninLocked_BlankLogin(t *testing.T) {

	store := &signinStore{}
	service, _ := newSigninService(store)

	require.False(t, service.IsSigninLocked(nil, ""))
	require.Equal(t, []string{"login:"}, store.keys())
}

/******************************************
 * SigninFailure and SigninSuccess
 ******************************************/

// TestSigninFailure_PenalizesSourceIP verifies that repeated failures get the source IP blocked
func TestSigninFailure_PenalizesSourceIP(t *testing.T) {

	store := &signinStore{}
	service, testDome := newSigninService(store)
	t.Cleanup(testDome.Close)

	request := signinRequest()

	// Six failures push the source IP over the Dome's block threshold of 5.
	for range 6 {
		service.SigninFailure(request, "target@example.com")
	}

	require.NotNil(t, testDome.VerifyRequest(request), "repeated failures should block the source IP")
	require.Empty(t, store.records, "IsSigninLocked records the attempt, not SigninFailure")
}

// TestSigninFailure_ToleratesNilRequest verifies that a nil request does not panic the service
func TestSigninFailure_ToleratesNilRequest(t *testing.T) {

	service, testDome := newSigninService(&signinStore{})
	t.Cleanup(testDome.Close)

	require.NotPanics(t, func() {
		service.SigninFailure(nil, "target@example.com")
	})
}

// TestSigninFailure_NoServerDoesNotPanic verifies that a failure with no database is reported, not fatal
func TestSigninFailure_NoServerDoesNotPanic(t *testing.T) {

	service, testDome := newSigninService(&signinStore{})
	t.Cleanup(testDome.Close)
	service.server = nil

	require.NotPanics(t, func() {
		service.SigninFailure(signinRequest(), "target")
	})
}

// TestSigninFailure_OneClientReachesTheLock verifies that the Dome lets one client make every attempt up to the
// lock, with one strike to spare, so the failure that locks the account can send its notice (BUG-004373)
func TestSigninFailure_OneClientReachesTheLock(t *testing.T) {

	store := &signinStore{}
	service, testDome := newSigninService(store)
	t.Cleanup(testDome.Close)

	request := signinRequest()
	testDome.Block(request) // a stray strike, such as a 403 from another page

	for attempt := range signinLockoutThreshold {
		require.NoError(t, testDome.VerifyRequest(request), "attempt %d is blocked by the Dome", attempt+1)
		require.False(t, service.IsSigninLocked(request, "target"))
		service.SigninFailure(request, "target")
	}

	require.Len(t, store.records, signinLockoutThreshold)
}

// TestSigninSuccess_LoginWithNoUserClearsNothing verifies that a success clears only by account
func TestSigninSuccess_LoginWithNoUserClearsNothing(t *testing.T) {

	store := &signinStore{}
	seedAttempts(store, "login:target", 3)

	service, _ := newSigninService(store)
	service.SigninSuccess(signinRequest(), "target")

	require.Len(t, store.records, 3)
}

// TestSigninSuccess_NoServerDoesNotPanic verifies that a success with no database is reported, not fatal
func TestSigninSuccess_NoServerDoesNotPanic(t *testing.T) {

	service, _ := newSigninService(&signinStore{})
	service.server = nil

	require.NotPanics(t, func() {
		service.SigninSuccess(nil, "target")
	})
}

/******************************************
 * ClearSigninAttempts and notifyOwner
 ******************************************/

// TestClearSigninAttempts_ClearsBothCounters verifies that a reset clears the username and email counters only
func TestClearSigninAttempts_ClearsBothCounters(t *testing.T) {

	user := model.NewUser()
	user.EmailAddress = " Alice@Example.COM "

	store := &signinStore{}
	seedAttempts(store, "user:"+user.UserID.Hex(), 4)
	seedAttempts(store, "email:alice@example.com", 4)
	seedAttempts(store, "login:alice@example.com", 1)
	seedAttempts(store, "user:"+primitive.NewObjectID().Hex(), 1)

	service, _ := newSigninService(store)

	require.NoError(t, service.ClearSigninAttempts(context.Background(), &user))
	require.Len(t, store.records, 2, "only other counters remain")
	require.NotContains(t, store.keys(), "user:"+user.UserID.Hex())
	require.NotContains(t, store.keys(), "email:alice@example.com")
}

// TestClearSigninAttempts_UserWithNoEmail verifies that a User with no address clears only their username counter
func TestClearSigninAttempts_UserWithNoEmail(t *testing.T) {

	user := model.NewUser()

	store := &signinStore{}
	seedAttempts(store, "user:"+user.UserID.Hex(), 2)
	seedAttempts(store, "email:", 2)

	service, _ := newSigninService(store)

	require.NoError(t, service.ClearSigninAttempts(context.Background(), &user))
	require.Equal(t, []string{"email:", "email:"}, store.keys())
}

// TestClearSigninAttempts_Refusals verifies that a nil User or a missing database is an error, never a panic
func TestClearSigninAttempts_Refusals(t *testing.T) {

	service, _ := newSigninService(&signinStore{})
	require.Error(t, service.ClearSigninAttempts(context.Background(), nil))

	service.server = nil
	user := model.NewUser()
	require.Error(t, service.ClearSigninAttempts(context.Background(), &user))
}

// TestNotifyOwner_LoginWithNoUser verifies that a lock on a login that names no User emails no one
func TestNotifyOwner_LoginWithNoUser(t *testing.T) {

	sent := 0

	service, _ := newSigninService(&signinStore{})
	service.sendLockoutNotice = func(data.Session, primitive.ObjectID) { sent++ }

	service.notifyOwner(signinSession{store: &signinStore{}}, signinAccount{key: "login:target", folded: true})
	require.Zero(t, sent)
}

// TestNotifyOwner_ClaimErrorSendsNothing verifies that a notice that cannot be claimed is not sent
func TestNotifyOwner_ClaimErrorSendsNothing(t *testing.T) {

	sent := 0

	service, _ := newSigninService(&signinStore{})
	service.sendLockoutNotice = func(data.Session, primitive.ObjectID) { sent++ }

	// The fake User collection is not MongoDB, so the claim fails
	service.notifyOwner(signinSession{store: &signinStore{}}, signinAccount{key: "user:x", userID: primitive.NewObjectID()})
	require.Zero(t, sent)
}

/******************************************
 * Wiring and failures below the service
 ******************************************/

// TestNewSterankoSigninService_WiresEveryDependency verifies that the constructor leaves nothing nil
func TestNewSterankoSigninService_WiresEveryDependency(t *testing.T) {

	factory := Factory{}
	service := NewSterankoSigninService(&factory)

	require.Same(t, factory.User(), service.userService)
	require.NotNil(t, service.server)
	require.NotNil(t, service.digitalDome)
	require.NotNil(t, service.clientIP)
	require.NotNil(t, service.sendLockoutNotice)
}

// TestSigninLocked_UserLookupErrorFailsClosed verifies that an attempt whose login cannot be resolved is refused
func TestSigninLocked_UserLookupErrorFailsClosed(t *testing.T) {

	store := &signinStore{}
	service, _ := newSigninService(store)
	service.server = signinServer{store: store, users: failingUserCollection{}}

	require.True(t, service.IsSigninLocked(signinRequest(), "alice"))
	require.Empty(t, store.records, "nothing is recorded for a login that was never resolved")

	// A success that cannot be resolved clears nothing, and does not panic
	seedAttempts(store, "login:alice", 2)
	service.SigninSuccess(signinRequest(), "alice")
	require.Len(t, store.records, 2)
}

// TestSigninLocked_DeleteErrorsAreReported verifies that a failed prune or removal neither panics nor opens a lock
func TestSigninLocked_DeleteErrorsAreReported(t *testing.T) {

	store := &signinStore{}
	seedAttempts(store, "login:target", signinLockoutThreshold)
	store.deleteErr = derp.Internal("test", "database is down")

	service, testDome := newSigninService(store)
	t.Cleanup(testDome.Close)

	require.True(t, service.IsSigninLocked(nil, "target"))
}

// TestClearSigninAttempts_DeleteError verifies that a reset whose clear fails returns the error
func TestClearSigninAttempts_DeleteError(t *testing.T) {

	store := &signinStore{deleteErr: derp.Internal("test", "database is down")}
	service, _ := newSigninService(store)

	user := model.NewUser()
	require.Error(t, service.ClearSigninAttempts(context.Background(), &user))
}

// TestSigninAttempt_OutlastsTheLockoutWindow verifies that MongoDB never deletes an attempt
// while it still counts toward a lockout
func TestSigninAttempt_OutlastsTheLockoutWindow(t *testing.T) {

	attempt := model.NewSigninAttempt("login:someone", "someone", "1.2.3.4", "test-agent")

	require.Greater(t, model.SigninAttemptRetention, signinLockoutWindow)
	require.True(t, attempt.ExpiresAt.After(time.Now().Add(signinLockoutWindow)))
}
