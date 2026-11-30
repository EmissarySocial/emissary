package service

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests trace one Following through the status changes that
// emissary-specs/projects/FOLLOWING-STATUS-LIFECYCLE.md describes, one poll or request at a time.

const lifecycleDay = int64(24 * 60 * 60)

// requireNear fails unless a stored timestamp is within a minute of the expected one
func requireNear(t *testing.T, expected int64, actual int64, message string) {
	t.Helper()
	require.InDelta(t, expected, actual, 60, message)
}

// newLifecycleService returns a Following service that writes into an in-memory collection, with
// room for every status broadcast that one long trace sends
func newLifecycleService() (Following, backoffSession, *backoffCollection) {

	collection := &backoffCollection{}
	updates := make(chan realtime.Message, 64)

	return Following{sseUpdateChannel: updates}, backoffSession{collection: collection}, collection
}

// isPollable reports whether the sweep would select a record with this status and date at `now`
func isPollable(following model.Following, now int64) bool {
	return pollableCriteria(now).Match(matchFollowing(following.Status, following.NextPoll))
}

/******************************************
 * Trace: a source that stops answering
 ******************************************/

// TestFollowingLifecycle_DeadHostBacksOffToPaused traces an ActivityPub Following whose host dies:
// four polls read FAILURE at the ordinary cadence, the fifth reads PAUSED at 90 days, and one
// good poll clears it (§1.4, D2, D3).
func TestFollowingLifecycle_DeadHostBacksOffToPaused(t *testing.T) {

	service, session, collection := newLifecycleService()
	lastRetrieved := time.Now().Unix() - (31 * lifecycleDay)

	following := model.NewFollowing()
	following.Method = model.FollowingMethodActivityPub
	following.Status = model.FollowingStatusSuccess
	following.LastPolled = lastRetrieved

	deadHost := errors.New("dial tcp: lookup gone.example: no such host")

	// Polls 1-4: the silence is long enough, but the count is not, so the record stays FAILURE
	for poll := 1; poll < unresponsiveAfterErrors; poll++ {

		require.NoError(t, service.SetStatusPollError(session, &following, deadHost))

		now := time.Now().Unix()
		require.Equal(t, model.FollowingStatusFailure, following.Status, "poll %d", poll)
		require.Equal(t, poll, following.ErrorCount)
		require.Contains(t, following.StatusMessage, "Could not reach this server")

		// RULE: D2 -- FAILURE keeps the success cadence, which is 30 days for ActivityPub
		requireNear(t, now+(30*lifecycleDay), following.NextPoll, "FAILURE must not change the cadence")

		// RULE: §1.4 -- a failure never moves LastPolled
		require.Equal(t, lastRetrieved, following.LastPolled)
	}

	// Poll 5: both conditions now hold, so polling backs off
	require.NoError(t, service.SetStatusPollError(session, &following, deadHost))

	now := time.Now().Unix()
	require.Equal(t, model.FollowingStatusPaused, following.Status)
	require.Equal(t, unresponsiveAfterErrors, following.ErrorCount)
	require.Equal(t, lastRetrieved, following.LastPolled)
	requireNear(t, now+(90*lifecycleDay), following.NextPoll, "PAUSED is re-checked in 90 days")

	// The sweep leaves it alone until that date, and picks it up afterwards
	require.False(t, isPollable(following, now))
	require.False(t, isPollable(following, now+(89*lifecycleDay)))
	require.True(t, isPollable(following, now+(91*lifecycleDay)))

	// Poll 6 fails as well: the record stays PAUSED and waits another 90 days
	require.NoError(t, service.SetStatusPollError(session, &following, deadHost))
	require.Equal(t, model.FollowingStatusPaused, following.Status)
	requireNear(t, time.Now().Unix()+(90*lifecycleDay), following.NextPoll, "a PAUSED failure waits 90 days again")

	// Poll 7 succeeds: one good poll restores everything
	require.NoError(t, service.SetStatusPollSuccess(session, &following))

	now = time.Now().Unix()
	require.Equal(t, model.FollowingStatusSuccess, following.Status)
	require.Zero(t, following.ErrorCount)
	require.Empty(t, following.StatusMessage)
	requireNear(t, now, following.LastPolled, "a success stamps LastPolled")
	requireNear(t, now+(30*lifecycleDay), following.NextPoll, "a success restores the ordinary cadence")

	// Every step above was written to the database
	require.Len(t, collection.saved, 7)
}

// TestFollowingLifecycle_RecentSuccessNeverPauses traces a POLL Following that fails many times
// soon after a good retrieval: the count alone never pauses it (§1.4).
func TestFollowingLifecycle_RecentSuccessNeverPauses(t *testing.T) {

	service, session, _ := newLifecycleService()

	following := model.NewFollowing()
	following.Method = model.FollowingMethodPoll
	following.Status = model.FollowingStatusSuccess
	following.LastPolled = time.Now().Unix() - (2 * lifecycleDay)

	for range 20 {
		require.NoError(t, service.SetStatusPollError(session, &following, derp.Internal("test", "Server exploded")))
		require.Equal(t, model.FollowingStatusFailure, following.Status)
		requireNear(t, time.Now().Unix()+lifecycleDay, following.NextPoll, "a POLL failure is retried in a day")
	}

	require.Equal(t, 20, following.ErrorCount)
}

/******************************************
 * Trace: a source that answers with a refusal or a deletion
 ******************************************/

// TestFollowingLifecycle_GoneIsImmediateAndFinal traces a 410 on the first poll: GONE at once,
// no NextPoll written, and never selected again (§1.4, §1.5, D4).
func TestFollowingLifecycle_GoneIsImmediateAndFinal(t *testing.T) {

	service, session, _ := newLifecycleService()
	lastRetrieved := time.Now().Unix() - lifecycleDay
	nextPoll := time.Now().Unix() - 1

	following := model.NewFollowing()
	following.Method = model.FollowingMethodActivityPub
	following.Status = model.FollowingStatusSuccess
	following.LastPolled = lastRetrieved
	following.NextPoll = nextPoll

	require.NoError(t, service.SetStatusPollError(session, &following, httpStatus(http.StatusGone)))

	require.Equal(t, model.FollowingStatusGone, following.Status)
	require.Equal(t, "This account has been deleted (410).", following.StatusMessage)
	require.Equal(t, 1, following.ErrorCount)

	// RULE: §8 -- GONE is excluded by status, so neither date is touched
	require.Equal(t, nextPoll, following.NextPoll)
	require.Equal(t, lastRetrieved, following.LastPolled)

	// The record is overdue, and stays unselected however long it waits
	require.False(t, isPollable(following, time.Now().Unix()))
	require.False(t, isPollable(following, time.Now().Unix()+(3650*lifecycleDay)))
}

// TestFollowingLifecycle_RefusalsPauseButNeverGone traces a long run of 401s: the record backs
// off to PAUSED, and no number of refusals makes it GONE (D4).
func TestFollowingLifecycle_RefusalsPauseButNeverGone(t *testing.T) {

	service, session, _ := newLifecycleService()

	following := model.NewFollowing()
	following.Method = model.FollowingMethodActivityPub
	following.Status = model.FollowingStatusSuccess
	following.LastPolled = time.Now().Unix() - (400 * lifecycleDay)

	for poll := 1; poll <= 12; poll++ {

		require.NoError(t, service.SetStatusPollError(session, &following, httpStatus(http.StatusUnauthorized)))
		require.NotEqual(t, model.FollowingStatusGone, following.Status, "poll %d", poll)

		if poll < unresponsiveAfterErrors {
			require.Equal(t, model.FollowingStatusFailure, following.Status, "poll %d", poll)
			continue
		}

		require.Equal(t, model.FollowingStatusPaused, following.Status, "poll %d", poll)
	}

	require.Contains(t, following.StatusMessage, "refused our request (401)")
}

/******************************************
 * Trace: a block rule arrives
 ******************************************/

// TestFollowingLifecycle_Block traces the rule cleanup's Block on a healthy record, and then a
// second Block of the same record, which writes nothing (§1.1).
func TestFollowingLifecycle_Block(t *testing.T) {

	service, session, collection := newLifecycleService()
	nextPoll := time.Now().Unix() - 1

	following := model.NewFollowing()
	following.Method = model.FollowingMethodPoll
	following.Status = model.FollowingStatusSuccess
	following.NextPoll = nextPoll

	require.NoError(t, service.Block(session, &following))

	require.Equal(t, model.FollowingStatusBlocked, following.Status)
	require.Equal(t, "You blocked this account", following.StatusMessage)
	require.Len(t, collection.saved, 1)

	// RULE: R8 -- the overdue date is left alone, and the status alone keeps the sweep away
	require.Equal(t, nextPoll, following.NextPoll)
	require.False(t, isPollable(following, time.Now().Unix()))

	// A second block rule covering the same actor finds nothing left to do
	require.NoError(t, service.Block(session, &following))
	require.Len(t, collection.saved, 1)
}

// TestFollowingLifecycle_BlockOverridesEveryHealthStatus confirms that a record already backed
// off, gone, or failing is still blocked, which is why BLOCKED was not merged into PAUSED (§5).
func TestFollowingLifecycle_BlockOverridesEveryHealthStatus(t *testing.T) {

	for _, status := range everyFollowingStatus() {

		if status == model.FollowingStatusBlocked {
			continue
		}

		service, session, collection := newLifecycleService()

		following := model.NewFollowing()
		following.Method = model.FollowingMethodPoll
		following.Status = status

		require.NoError(t, service.Block(session, &following), status)
		require.Equal(t, model.FollowingStatusBlocked, following.Status, status)
		require.Len(t, collection.saved, 1, status)
	}
}

/******************************************
 * Trace: a request that asks to follow again
 ******************************************/

// TestFollowingLifecycle_DoResumeIsRefusedWhileBlocked traces "Follow Again" on a record whose
// block rule still exists: Save refuses before it reads a Folder or writes anything (R11).
func TestFollowingLifecycle_DoResumeIsRefusedWhileBlocked(t *testing.T) {

	// Every other dependency is nil, so reaching one would panic
	service, _, collection := newLifecycleService()
	userID := primitive.NewObjectID()

	ruleService, session := newRuleService(&ruleStore{records: []model.RuleSummary{
		summaryRule(userID, model.RuleTypeActor, model.RuleActionBlock, blockedActorURL),
	}})
	service.ruleService = ruleService

	following := model.NewFollowing()
	following.CreateDate = lifecycleDay
	following.UserID = userID
	following.FolderID.Set(primitive.NewObjectID())
	following.URL = blockedActorURL
	following.ProfileURL = blockedActorURL
	following.Status = model.FollowingStatusDoResume

	err := service.Save(session, &following, "Follow Again")

	require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
	require.Equal(t, "You have blocked this account. Remove the block rule before following it.", derp.Message(err))
	require.Empty(t, collection.saved)
}

// TestFollowingLifecycle_SchemaAcceptsEveryStatus confirms that a form can write every status,
// DO-RESUME and BLOCKED included, and nothing outside the vocabulary.
func TestFollowingLifecycle_SchemaAcceptsEveryStatus(t *testing.T) {

	service := NewFollowing()
	schema := service.Schema()

	for _, status := range everyFollowingStatus() {

		following := model.NewFollowing()

		require.NoError(t, schema.Set(&following, "status", status), status)
		require.Equal(t, status, following.Status)
	}

	following := model.NewFollowing()
	require.Error(t, schema.Set(&following, "status", "WAT"))
}

// TestFollowingLifecycle_DisconnectSkipsBlocked pins that a BLOCKED Following owes no second
// Undo: Block sent one, so deleting the record afterwards sends nothing.
func TestFollowingLifecycle_DisconnectSkipsBlocked(t *testing.T) {

	// The Outbox2 service is nil, so sending an Undo would panic
	service := Following{}

	following := model.NewFollowing()
	following.Method = model.FollowingMethodActivityPub
	following.Status = model.FollowingStatusBlocked

	require.NotPanics(t, func() { service.Disconnect(nil, &following) })

	// The same record in any other status does send one
	following.Status = model.FollowingStatusSuccess

	require.Panics(t, func() { service.Disconnect(nil, &following) })
}
