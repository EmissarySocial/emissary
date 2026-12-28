package service

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// These traces hold BUG-159 against the local replica set: a hidden profile is not part of the
// social web, so it cannot follow an ActivityPub actor, and its follows of actors stop polling.

// hide makes the fixture's User a hidden profile
func (fixture lifecycleFixture) hide(t *testing.T) {

	t.Helper()

	user := model.NewUser()
	require.NoError(t, fixture.service.userService.LoadByID(fixture.session, fixture.userID, &user))

	user.IsPublic = false
	require.NoError(t, fixture.session.Collection("User").Save(&user, "Fixture"))
}

// serveActorWithInbox gives the fixture a real ActivityStream client, and returns the address of
// a local server that answers with an ActivityPub actor
func (fixture lifecycleFixture) serveActorWithInbox(t *testing.T) string {

	t.Helper()

	var actorURL string

	actorURL = fixture.serveActors(t, func(writer http.ResponseWriter, _ *http.Request) {

		actor := map[string]any{
			"@context": "https://www.w3.org/ns/activitystreams",
			"id":       actorURL,
			"type":     "Person",
			"name":     "Alice",
			"inbox":    actorURL + "/inbox",
			"outbox":   actorURL + "/outbox",
		}

		writer.Header().Set("Content-Type", "application/activity+json")
		_ = json.NewEncoder(writer).Encode(actor) //nolint:errcheck // a failed write fails the test's load
	})

	return actorURL
}

// requireHiddenRefusal fails unless the error is the hidden-profile refusal
func requireHiddenRefusal(t *testing.T, err error, message string) {

	t.Helper()

	require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err), message)
	require.Contains(t, derp.RootMessage(err), "Your profile is hidden", message)
}

/******************************************
 * Trace: POST /@me/settings/following-edit
 ******************************************/

// TestFollowingSaveTrace_HiddenProblemEditKeepsTheEdit traces a hidden profile editing a record
// that shows a problem: the edit is stored, and nothing reconnects.
func TestFollowingSaveTrace_HiddenProblemEditKeepsTheEdit(t *testing.T) {

	fixture := newLifecycleFixture(t)
	fixture.hide(t)

	for _, method := range []string{"", model.FollowingMethodPoll, model.FollowingMethodActivityPub} {
		for _, status := range []string{model.FollowingStatusFailure, model.FollowingStatusPaused, model.FollowingStatusGone} {

			followingID := fixture.seed(t, status, method, 0)

			following := fixture.load(t, followingID)
			following.Notes = "Edited by the owner"

			// The ActivityStream service is nil, so a reconnect would panic
			require.NoError(t, fixture.service.Save(fixture.session, &following, "Edited"), method+" "+status)

			stored := fixture.load(t, followingID)
			require.Equal(t, "Edited by the owner", stored.Notes, method+" "+status)
			require.Equal(t, status, stored.Status, method+" "+status)
			require.Equal(t, "seeded "+status, stored.StatusMessage, method+" "+status)
			require.Equal(t, 3, stored.ErrorCount, method+" "+status)
		}
	}
}

// TestFollowingSaveTrace_HiddenDoResumeIsRefused traces "Follow Again" from a hidden profile:
// the save is refused with the next step, and nothing is fetched.
func TestFollowingSaveTrace_HiddenDoResumeIsRefused(t *testing.T) {

	fixture := newLifecycleFixture(t)
	fixture.hide(t)

	followingID := fixture.seed(t, model.FollowingStatusBlocked, model.FollowingMethodActivityPub, 0)

	following := fixture.load(t, followingID)
	following.Status = model.FollowingStatusDoResume

	requireHiddenRefusal(t, fixture.service.Save(fixture.session, &following, "Follow Again"), "DO-RESUME")
}

// TestFollowingSaveTrace_HiddenNewFollowOfActorIsRefused traces a hidden profile's first follow of
// a peer that answers: the actor has an inbox, so the save is refused and no Follow is queued.
func TestFollowingSaveTrace_HiddenNewFollowOfActorIsRefused(t *testing.T) {

	fixture := newLifecycleFixture(t)
	fixture.hide(t)
	actorURL := fixture.serveActorWithInbox(t)

	followingID := fixture.seed(t, model.FollowingStatusNew, "", 0)
	following := fixture.load(t, followingID)
	following.URL = actorURL

	requireHiddenRefusal(t, fixture.service.Save(fixture.session, &following, "Edited"), "actor with an inbox")

	stored := fixture.load(t, followingID)
	require.Equal(t, model.FollowingStatusNew, stored.Status, "the refusal writes no status")
}

// TestFollowingSaveTrace_HiddenNewFollowRefusedBySignature traces a hidden profile's first follow
// of a peer that verifies signatures: its 403 becomes the next step, not a stored FAILURE.
func TestFollowingSaveTrace_HiddenNewFollowRefusedBySignature(t *testing.T) {

	for _, statusCode := range []int{http.StatusUnauthorized, http.StatusForbidden} {

		fixture := newLifecycleFixture(t)
		fixture.hide(t)
		actorURL := fixture.refuseActors(t, statusCode)

		followingID := fixture.seed(t, model.FollowingStatusNew, "", 0)
		following := fixture.load(t, followingID)
		following.URL = actorURL

		requireHiddenRefusal(t, fixture.service.Save(fixture.session, &following, "Edited"), http.StatusText(statusCode))

		stored := fixture.load(t, followingID)
		require.Equal(t, model.FollowingStatusNew, stored.Status, "the refusal writes no FAILURE")
	}
}

// TestFollowingSaveTrace_PublicNewFollowRefusedBySignature confirms that a public profile's 403
// is reported as it was, because only a hidden profile's key is unpublished
func TestFollowingSaveTrace_PublicNewFollowRefusedBySignature(t *testing.T) {

	fixture := newLifecycleFixture(t)
	actorURL := fixture.refuseActors(t, http.StatusForbidden)

	followingID := fixture.seed(t, model.FollowingStatusNew, "", 0)
	following := fixture.load(t, followingID)
	following.URL = actorURL

	err := fixture.service.Save(fixture.session, &following, "Edited")

	require.Error(t, err)
	require.NotContains(t, derp.RootMessage(err), "Your profile is hidden")
}

/******************************************
 * Trace: Following.Follow
 ******************************************/

// TestFollowingFollowTrace_HiddenIsRefused traces Follow() from a hidden profile: it is refused
// before the handle is resolved or anything is fetched.
func TestFollowingFollowTrace_HiddenIsRefused(t *testing.T) {

	fixture := newLifecycleFixture(t)
	fixture.hide(t)

	// The ActivityStream service is nil, so resolving or fetching would panic
	_, err := fixture.service.Follow(fixture.session, fixture.userID, "@alice@remote.example")
	requireHiddenRefusal(t, err, "Follow")
}

/******************************************
 * Trace: PollFollowing-Record and ConnectPushService
 ******************************************/

// TestFollowingPauseWhileHidden_PausesActors traces a poll of a hidden profile's follow of an
// actor, or of a source not yet known: the next poll moves one interval ahead, and nothing else.
func TestFollowingPauseWhileHidden_PausesActors(t *testing.T) {

	fixture := newLifecycleFixture(t)
	user := model.NewUser()

	for _, method := range []string{"", model.FollowingMethodActivityPub} {
		for _, status := range []string{model.FollowingStatusSuccess, model.FollowingStatusFailure, model.FollowingStatusPaused} {

			followingID := fixture.seed(t, status, method, 0)
			following := fixture.load(t, followingID)
			before := time.Now().Unix()

			isPaused, err := fixture.service.PauseWhileHidden(fixture.session, &user, &following)
			require.NoError(t, err, method+" "+status)
			require.True(t, isPaused, method+" "+status)

			stored := fixture.load(t, followingID)
			require.GreaterOrEqual(t, stored.NextPoll, before+(pollHours(method)*60*60), method+" "+status)
			require.Equal(t, status, stored.Status, method+" "+status)
			require.Equal(t, "seeded "+status, stored.StatusMessage, method+" "+status)
			require.Equal(t, 3, stored.ErrorCount, method+" "+status)
		}
	}
}

// TestFollowingPauseWhileHidden_KeepsFeedsAndPublicProfiles confirms that a feed still polls for
// a hidden profile, and that a public profile's follows are never paused
func TestFollowingPauseWhileHidden_KeepsFeedsAndPublicProfiles(t *testing.T) {

	fixture := newLifecycleFixture(t)

	hidden := model.NewUser()
	public := model.NewUser()
	public.IsPublic = true

	feedID := fixture.seed(t, model.FollowingStatusSuccess, model.FollowingMethodPoll, 0)
	feed := fixture.load(t, feedID)

	isPaused, err := fixture.service.PauseWhileHidden(fixture.session, &hidden, &feed)
	require.NoError(t, err)
	require.False(t, isPaused, "a hidden profile may still follow a feed")

	actorID := fixture.seed(t, model.FollowingStatusSuccess, model.FollowingMethodActivityPub, 0)
	actor := fixture.load(t, actorID)

	isPaused, err = fixture.service.PauseWhileHidden(fixture.session, &public, &actor)
	require.NoError(t, err)
	require.False(t, isPaused, "a public profile follows everything")

	require.Zero(t, fixture.load(t, feedID).NextPoll)
	require.Zero(t, fixture.load(t, actorID).NextPoll)
}
