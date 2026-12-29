package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/benpate/data"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests trace whole requests from FOLLOWING-STATUS-LIFECYCLE.md against the local replica
// set, because Save counts Followings with a raw MongoDB update that no fake collection accepts.

// lifecycleFixture is a Following service wired to a real database, with one public User and one Folder
type lifecycleFixture struct {
	service *Following
	server  data.Server
	session data.Session
	userID  primitive.ObjectID
	folder  model.Folder
}

// newLifecycleFixture returns a fixture whose network-facing services are nil, so a trace that
// reaches the network panics.
func newLifecycleFixture(t *testing.T) lifecycleFixture {

	t.Helper()

	server, session := newReplicaSetSession(t)

	folderService := NewFolder()
	userService := NewUser()
	ruleService := NewRule()

	service := NewFollowing()
	service.folderService = &folderService
	service.userService = &userService
	service.ruleService = &ruleService
	service.sseUpdateChannel = make(chan realtime.Message, 64)

	userID := primitive.NewObjectID()
	folder := newTestFolder(userID, "Inbox", 1)
	require.NoError(t, session.Collection("Folder").Save(&folder, "Fixture"))

	// A hidden profile cannot follow actors, so the traces start from a public one (BUG-159)
	user := model.NewUser()
	user.UserID = userID
	user.IsPublic = true
	require.NoError(t, session.Collection("User").Save(&user, "Fixture"))

	return lifecycleFixture{service: &service, server: server, session: session, userID: userID, folder: folder}
}

// refuseActors gives the fixture a real ActivityStream client, and returns the address of a
// local server that answers every Actor request with the given HTTP status
func (fixture lifecycleFixture) refuseActors(t *testing.T, statusCode int) string {

	t.Helper()

	return fixture.serveActors(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(statusCode)
	})
}

// serveActors gives the fixture a real ActivityStream client, and returns the address of a
// local server that answers every Actor request with the given handler. The test fails if no signed
// request reaches that server.
func (fixture lifecycleFixture) serveActors(t *testing.T, handler http.HandlerFunc) string {

	t.Helper()

	var signedRequests atomic.Int64

	remote := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Signature") != "" {
			signedRequests.Add(1)
		}
		handler(writer, request)
	}))

	t.Cleanup(func() {
		remote.Close()
		require.Positive(t, signedRequests.Load(), "a signed request reaches the actor's server")
	})

	// The client signs as the fixture's User, whose key is made on first use
	keyService := NewEncryptionKey()
	keyService.masterKey = testDomainCipher
	fixture.service.userService.keyService = &keyService
	fixture.service.userService.host = "http://localhost"

	locatorService := NewLocator()
	locatorService.userService = fixture.service.userService

	activityService := NewActivityStream()
	activityService.hostname = "localhost"
	activityService.carpool = clients.NewCarpool()
	activityService.ruleService = fixture.service.ruleService
	activityService.getCommonDatabase = func() data.Server { return fixture.server }

	activityService.locatorService = &locatorService
	activityService.newSession = func(time.Duration) (data.Session, context.CancelFunc, error) {
		return fixture.session, func() {}, nil
	}

	fixture.service.activityService = &activityService

	return remote.URL + "/actor"
}

// seed stores one Following directly, the way the status writers do, and returns its ID
func (fixture lifecycleFixture) seed(t *testing.T, status string, method string, nextPoll int64) primitive.ObjectID {

	t.Helper()

	following := model.NewFollowing()
	following.UserID = fixture.userID
	following.FolderID.Set(fixture.folder.FolderID)
	following.Folder = fixture.folder.Label
	following.URL = "https://remote.example/@" + following.FollowingID.Hex()
	following.ProfileURL = following.URL
	following.Method = method
	following.Status = status
	following.StatusMessage = "seeded " + status
	following.ErrorCount = 3
	following.NextPoll = nextPoll

	require.NoError(t, fixture.session.Collection("Following").Save(&following, "Fixture"))

	return following.FollowingID
}

// load reads one Following back from the database, as a new request would
func (fixture lifecycleFixture) load(t *testing.T, followingID primitive.ObjectID) model.Following {

	t.Helper()

	following := model.NewFollowing()
	require.NoError(t, fixture.service.LoadByID(fixture.session, fixture.userID, followingID, &following))

	return following
}

/******************************************
 * Trace: POST /@me/settings/following-edit
 ******************************************/

// TestFollowingSaveTrace_HealthyEditDoesNotReconnect traces an owner editing a SUCCESS record:
// the edit is stored, and nothing reaches the rules or the network (§1.7).
func TestFollowingSaveTrace_HealthyEditDoesNotReconnect(t *testing.T) {

	fixture := newLifecycleFixture(t)

	for _, status := range []string{model.FollowingStatusSuccess, model.FollowingStatusLoading, model.FollowingStatusImportPending} {

		// The method is empty, so a reconnect would go on to the nil ActivityStream service and panic
		followingID := fixture.seed(t, status, "", 0)

		following := fixture.load(t, followingID)
		following.Notes = "Edited by the owner"

		require.NoError(t, fixture.service.Save(fixture.session, &following, "Edited"), status)

		stored := fixture.load(t, followingID)
		require.Equal(t, "Edited by the owner", stored.Notes)
		require.Equal(t, status, stored.Status)
		require.Equal(t, 3, stored.ErrorCount)
		require.Equal(t, "seeded "+status, stored.StatusMessage)
	}
}

// TestFollowingSaveTrace_BlockedEditStaysBlocked traces a save of a BLOCKED record that leaves
// its status alone: the edit is stored, and nothing reaches the rules or the network (R11).
func TestFollowingSaveTrace_BlockedEditStaysBlocked(t *testing.T) {

	fixture := newLifecycleFixture(t)
	followingID := fixture.seed(t, model.FollowingStatusBlocked, model.FollowingMethodActivityPub, 0)

	following := fixture.load(t, followingID)
	following.Notes = "Edited by the owner"

	// The ActivityStream service is nil, so a reconnect would panic here
	require.NoError(t, fixture.service.Save(fixture.session, &following, "Edited"))

	stored := fixture.load(t, followingID)
	require.Equal(t, "Edited by the owner", stored.Notes)
	require.Equal(t, model.FollowingStatusBlocked, stored.Status)
	require.Equal(t, "seeded "+model.FollowingStatusBlocked, stored.StatusMessage)
}

// TestFollowingSaveTrace_DoResumeReconnects traces "Follow Again" on a BLOCKED record whose
// block rule is gone: the save passes the rules check and goes on to fetch the actor.
func TestFollowingSaveTrace_DoResumeReconnects(t *testing.T) {

	fixture := newLifecycleFixture(t)
	followingID := fixture.seed(t, model.FollowingStatusBlocked, model.FollowingMethodActivityPub, 0)

	following := fixture.load(t, followingID)
	following.Status = model.FollowingStatusDoResume

	// The ActivityStream service is nil, so the panic IS the proof that Connect went to the network
	require.Panics(t, func() {
		_ = fixture.service.Save(fixture.session, &following, "Follow Again") //nolint:errcheck // the panic is the assertion
	})
}

// TestFollowingSaveTrace_DoResumeNeverRests traces "Follow Again" when the actor cannot be
// loaded: the save succeeds, and the stored record shows FAILURE with a reason, not DO-RESUME.
func TestFollowingSaveTrace_DoResumeNeverRests(t *testing.T) {

	fixture := newLifecycleFixture(t)
	actorURL := fixture.refuseActors(t, http.StatusInternalServerError)
	followingID := fixture.seed(t, model.FollowingStatusBlocked, model.FollowingMethodActivityPub, 0)

	following := fixture.load(t, followingID)
	following.URL = actorURL
	following.Status = model.FollowingStatusDoResume

	require.NoError(t, fixture.service.Save(fixture.session, &following, "Follow Again"))

	stored := fixture.load(t, followingID)
	require.Equal(t, model.FollowingStatusFailure, stored.Status)
	require.Equal(t, 1, stored.ErrorCount)
	require.NotEmpty(t, stored.StatusMessage)
}

// TestFollowingFollowTrace_BlockedRecordResumes traces Follow() for an actor whose Following is
// BLOCKED: it asks for DO-RESUME through Save, and so goes on to fetch the actor.
func TestFollowingFollowTrace_BlockedRecordResumes(t *testing.T) {

	fixture := newLifecycleFixture(t)
	followingID := fixture.seed(t, model.FollowingStatusBlocked, model.FollowingMethodActivityPub, 0)
	following := fixture.load(t, followingID)

	require.Panics(t, func() {
		_, _ = fixture.service.Follow(fixture.session, fixture.userID, following.ProfileURL) //nolint:errcheck // the panic is the assertion
	})
}

// TestFollowingSaveTrace_ProblemRecordRetries traces a save of a record that shows its owner a
// problem: it passes the rules check and goes on to fetch the actor, whatever its method (§1.7).
func TestFollowingSaveTrace_ProblemRecordRetries(t *testing.T) {

	fixture := newLifecycleFixture(t)

	for _, method := range []string{"", model.FollowingMethodPoll, model.FollowingMethodActivityPub} {
		for _, status := range []string{model.FollowingStatusFailure, model.FollowingStatusPaused, model.FollowingStatusGone} {

			followingID := fixture.seed(t, status, method, 0)
			following := fixture.load(t, followingID)

			// The ActivityStream service is nil, so the panic IS the proof that Connect went to the network
			require.Panics(t, func() {
				_ = fixture.service.Save(fixture.session, &following, "Edited") //nolint:errcheck // the panic is the assertion
			}, method+" "+status)

			// Save clears these two before it connects
			require.Zero(t, following.ErrorCount, status)
			require.Empty(t, following.StatusMessage, status)
		}
	}
}

// TestFollowingSaveTrace_NewRecordConnects traces the first save of a record that has never
// connected: it goes on to fetch the actor.
func TestFollowingSaveTrace_NewRecordConnects(t *testing.T) {

	fixture := newLifecycleFixture(t)
	followingID := fixture.seed(t, model.FollowingStatusNew, "", 0)
	following := fixture.load(t, followingID)

	require.Panics(t, func() {
		_ = fixture.service.Save(fixture.session, &following, "Edited") //nolint:errcheck // the panic is the assertion
	})
}

// TestFollowingSaveTrace_FailedRetryKeepsTheEdit traces a retry whose actor cannot be loaded:
// the save succeeds, the owner's edit is stored, and the record says why it failed (§1.7).
func TestFollowingSaveTrace_FailedRetryKeepsTheEdit(t *testing.T) {

	fixture := newLifecycleFixture(t)
	actorURL := fixture.refuseActors(t, http.StatusInternalServerError)

	for _, method := range []string{"", model.FollowingMethodActivityPub} {
		for _, status := range []string{model.FollowingStatusFailure, model.FollowingStatusPaused, model.FollowingStatusGone} {

			followingID := fixture.seed(t, status, method, 0)

			following := fixture.load(t, followingID)
			following.URL = actorURL
			following.Notes = "Edited by the owner"

			require.NoError(t, fixture.service.Save(fixture.session, &following, "Edited"), method+" "+status)

			stored := fixture.load(t, followingID)
			require.Equal(t, "Edited by the owner", stored.Notes)
			require.Equal(t, model.FollowingStatusFailure, stored.Status)
			require.Equal(t, 1, stored.ErrorCount, "the count restarts with this attempt")
			require.NotEmpty(t, stored.StatusMessage)
			require.NotEqual(t, "seeded "+status, stored.StatusMessage)
		}
	}
}

// TestFollowingSaveTrace_FailedFirstConnectionIsRefused confirms that only a retry is forgiven:
// a NEW record whose actor cannot be loaded still fails the save, so the form shows the error.
func TestFollowingSaveTrace_FailedFirstConnectionIsRefused(t *testing.T) {

	fixture := newLifecycleFixture(t)
	actorURL := fixture.refuseActors(t, http.StatusInternalServerError)

	followingID := fixture.seed(t, model.FollowingStatusNew, "", 0)
	following := fixture.load(t, followingID)
	following.URL = actorURL

	require.Error(t, fixture.service.Save(fixture.session, &following, "Edited"))
}

/******************************************
 * Trace: the PollFollowing-Index sweep
 ******************************************/

// TestRangePollableTrace_SelectsByStatusAndDate runs the sweep's real query over one record of
// every status, so the in-memory rule in TestPollableCriteria is also pinned as MongoDB reads it (§1.5).
func TestRangePollableTrace_SelectsByStatusAndDate(t *testing.T) {

	fixture := newLifecycleFixture(t)
	overdue := time.Now().Unix() - 60
	notDue := time.Now().Unix() + (90 * lifecycleDay)

	overdueIDs := map[primitive.ObjectID]string{}

	for _, status := range everyFollowingStatus() {
		overdueIDs[fixture.seed(t, status, model.FollowingMethodActivityPub, overdue)] = status
	}

	// A PAUSED record inside its 90-day wait
	waitingID := fixture.seed(t, model.FollowingStatusPaused, model.FollowingMethodActivityPub, notDue)

	followings, err := fixture.service.RangePollable(fixture.session)
	require.NoError(t, err)

	selected := map[string]bool{}

	for following := range followings {
		require.NotEqual(t, waitingID, following.FollowingID, "a PAUSED record is not polled before its date")
		selected[overdueIDs[following.FollowingID]] = true
	}

	// RULE: R8 and D4 -- BLOCKED and GONE are never selected, however overdue
	require.False(t, selected[model.FollowingStatusBlocked])
	require.False(t, selected[model.FollowingStatusGone])

	// Everything else that is overdue is selected.  NEW, LOADING, and IMPORT-PENDING are among
	// them, which is BUG-156's subject and is pinned here as current behavior.
	require.Len(t, selected, len(everyFollowingStatus())-2)
	require.True(t, selected[model.FollowingStatusPaused])
	require.True(t, selected[model.FollowingStatusImportPending])
}

// TestRangePollableFeed_SelectsOneFeedsDueFollowers runs the feed task's real query, which polls
// the due followers of one feed together and leaves every other Following to its own task
func TestRangePollableFeed_SelectsOneFeedsDueFollowers(t *testing.T) {

	fixture := newLifecycleFixture(t)
	overdue := time.Now().Unix() - 60
	notDue := time.Now().Unix() + lifecycleDay

	const feedURL = "https://feed.example/rss"

	// seedFeed stores one Following of the given feed
	seedFeed := func(status string, method string, nextPoll int64, profileURL string) primitive.ObjectID {
		following := fixture.load(t, fixture.seed(t, status, method, nextPoll))
		following.ProfileURL = profileURL
		require.NoError(t, fixture.session.Collection("Following").Save(&following, "Fixture"))
		return following.FollowingID
	}

	first := seedFeed(model.FollowingStatusSuccess, model.FollowingMethodPoll, overdue, feedURL)
	second := seedFeed(model.FollowingStatusFailure, model.FollowingMethodPoll, overdue, feedURL)

	// None of these is polled by the feed's task
	seedFeed(model.FollowingStatusSuccess, model.FollowingMethodPoll, notDue, feedURL)
	seedFeed(model.FollowingStatusSuccess, model.FollowingMethodPoll, overdue, "https://other.example/rss")
	seedFeed(model.FollowingStatusSuccess, model.FollowingMethodActivityPub, overdue, feedURL)
	seedFeed(model.FollowingStatusDoResume, model.FollowingMethodPoll, overdue, feedURL)
	seedFeed(model.FollowingStatusGone, model.FollowingMethodPoll, overdue, feedURL)

	followings, err := fixture.service.RangePollableFeed(fixture.session, feedURL)
	require.NoError(t, err)

	selected := []primitive.ObjectID{}

	for following := range followings {
		selected = append(selected, following.FollowingID)
	}

	require.ElementsMatch(t, []primitive.ObjectID{first, second}, selected)
}

/******************************************
 * Trace: an inbound Move
 ******************************************/

// TestFollowingMoveTrace_BlockedRecordStaysBlocked traces a Move that reaches a BLOCKED record
// whose block rule is gone: nothing is written and nothing is fetched (BUG-157, §2.1).
func TestFollowingMoveTrace_BlockedRecordStaysBlocked(t *testing.T) {

	fixture := newLifecycleFixture(t)
	followingID := fixture.seed(t, model.FollowingStatusBlocked, model.FollowingMethodActivityPub, 0)
	following := fixture.load(t, followingID)
	profileURL := following.ProfileURL

	// The ActivityStream service is nil, so a reconnect would panic here
	require.NoError(t, fixture.service.Move(fixture.session, &following, "https://elsewhere.example/@moved"))

	stored := fixture.load(t, followingID)
	require.Equal(t, model.FollowingStatusBlocked, stored.Status)
	require.Equal(t, profileURL, stored.ProfileURL)
	require.Equal(t, model.FollowingMethodActivityPub, stored.Method)
}

// TestFollowingMoveTrace_HealthyRecordReconnects confirms that the BLOCKED refusal is the only
// one: a Move of any other record resets it and goes on to fetch the new actor.
func TestFollowingMoveTrace_HealthyRecordReconnects(t *testing.T) {

	fixture := newLifecycleFixture(t)
	followingID := fixture.seed(t, model.FollowingStatusSuccess, model.FollowingMethodActivityPub, 0)
	following := fixture.load(t, followingID)

	require.Panics(t, func() {
		_ = fixture.service.Move(fixture.session, &following, "https://elsewhere.example/@moved") //nolint:errcheck // the panic is the assertion
	})

	require.Equal(t, model.FollowingStatusNew, following.Status)
	require.Equal(t, "https://elsewhere.example/@moved", following.ProfileURL)
}

// TestFollowingMoveTrace_SameAddressChangesNothing confirms that a Move to the address a record
// already follows leaves a BLOCKED record blocked.
func TestFollowingMoveTrace_SameAddressChangesNothing(t *testing.T) {

	fixture := newLifecycleFixture(t)
	followingID := fixture.seed(t, model.FollowingStatusBlocked, model.FollowingMethodActivityPub, 0)
	following := fixture.load(t, followingID)

	require.NoError(t, fixture.service.Move(fixture.session, &following, following.ProfileURL))
	require.Equal(t, model.FollowingStatusBlocked, fixture.load(t, followingID).Status)
}
