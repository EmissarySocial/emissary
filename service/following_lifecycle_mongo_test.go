package service

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests trace whole requests from FOLLOWING-STATUS-LIFECYCLE.md against the local replica
// set, because Save counts Followings with a raw MongoDB update that no fake collection accepts.

// lifecycleFixture is a Following service wired to a real database, with one User and one Folder
type lifecycleFixture struct {
	service *Following
	session data.Session
	userID  primitive.ObjectID
	folder  model.Folder
}

// newLifecycleFixture returns a fixture whose network-facing services are nil, so a trace that
// reaches the network panics.
func newLifecycleFixture(t *testing.T) lifecycleFixture {

	t.Helper()

	_, session := newReplicaSetSession(t)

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

	return lifecycleFixture{service: &service, session: session, userID: userID, folder: folder}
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

// TestFollowingSaveTrace_BlockedIsReadOnly traces an owner posting the edit form for a BLOCKED
// record: the save is refused and the stored record is unchanged (§1.8).
func TestFollowingSaveTrace_BlockedIsReadOnly(t *testing.T) {

	fixture := newLifecycleFixture(t)
	followingID := fixture.seed(t, model.FollowingStatusBlocked, model.FollowingMethodActivityPub, 0)

	following := fixture.load(t, followingID)
	following.Notes = "Edited by the owner"

	err := fixture.service.Save(fixture.session, &following, "Edited")

	require.Equal(t, 422, derp.ErrorCode(err))

	stored := fixture.load(t, followingID)
	require.Empty(t, stored.Notes)
	require.Equal(t, model.FollowingStatusBlocked, stored.Status)
}

// TestFollowingSaveTrace_NeverConnectedRecordRetries traces a save of a problem record that never
// chose a method: it passes the rules check and goes on to fetch the actor (§1.7).
func TestFollowingSaveTrace_NeverConnectedRecordRetries(t *testing.T) {

	fixture := newLifecycleFixture(t)

	for _, status := range []string{model.FollowingStatusNew, model.FollowingStatusFailure, model.FollowingStatusPaused, model.FollowingStatusGone} {

		followingID := fixture.seed(t, status, "", 0)
		following := fixture.load(t, followingID)

		// The ActivityStream service is nil, so the panic IS the proof that Connect went to the network
		require.Panics(t, func() {
			_ = fixture.service.Save(fixture.session, &following, "Edited") //nolint:errcheck // the panic is the assertion
		}, status)

		// Save clears these two before it connects
		require.Zero(t, following.ErrorCount, status)
		require.Empty(t, following.StatusMessage, status)
	}
}

// TestFollowingSaveTrace_ActivityPubRecordIsNotRetried pins a GAP in §1.7, as current behavior:
// saving a FAILURE, PAUSED, or GONE record that follows through ActivityPub reconnects nothing.
func TestFollowingSaveTrace_ActivityPubRecordIsNotRetried(t *testing.T) {

	fixture := newLifecycleFixture(t)
	overdue := time.Now().Unix() - 1

	for _, status := range []string{model.FollowingStatusFailure, model.FollowingStatusPaused, model.FollowingStatusGone} {

		followingID := fixture.seed(t, status, model.FollowingMethodActivityPub, overdue)
		following := fixture.load(t, followingID)

		// Asserting the GAP: Connect returns at "already following via ActivityPub", so the save
		// succeeds without a Follow, a fetch, or a status change.  A fix will fail here.
		require.NoError(t, fixture.service.Save(fixture.session, &following, "Edited"), status)

		// Asserting the GAP: the error count and message are cleared in memory AFTER the write
		require.Zero(t, following.ErrorCount)
		require.Empty(t, following.StatusMessage)

		stored := fixture.load(t, followingID)
		require.Equal(t, status, stored.Status, "the stored status is the one the owner tried to fix")
		require.Equal(t, 3, stored.ErrorCount)
		require.Equal(t, "seeded "+status, stored.StatusMessage)
		require.Equal(t, overdue, stored.NextPoll)
	}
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

/******************************************
 * Trace: an inbound Move
 ******************************************/

// TestFollowingMoveTrace_BlockedRecordReconnects pins BUG-157 (§2.1) as current behavior: Move
// resets a BLOCKED record to NEW before it saves, so the BLOCKED refusal never sees the block.
func TestFollowingMoveTrace_BlockedRecordReconnects(t *testing.T) {

	fixture := newLifecycleFixture(t)
	followingID := fixture.seed(t, model.FollowingStatusBlocked, model.FollowingMethodActivityPub, 0)
	following := fixture.load(t, followingID)

	// Asserting the BUG: with the block rule gone, the save passes both R11 gates and goes on to
	// fetch the new actor.  The ActivityStream service is nil, so the panic is that fetch.
	require.Panics(t, func() {
		_ = fixture.service.Move(fixture.session, &following, "https://elsewhere.example/@moved") //nolint:errcheck // the panic is the assertion
	})

	// Asserting the BUG: this session has no transaction, so the write before the fetch is kept
	stored := fixture.load(t, followingID)
	require.Equal(t, model.FollowingStatusNew, stored.Status)
	require.Equal(t, "https://elsewhere.example/@moved", stored.ProfileURL)
	require.Empty(t, stored.Method)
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
