package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests lock the R11 gate at the top of Connect. That gate is what MAKES the asrules reveal on
// the actor fetch safe: with the reveal in place, the rules client no longer refuses the fetch, so a
// BLOCK is enforced here or nowhere. Every case leaves activityService nil on purpose -- a panic
// would prove the gate let execution through to the network.

// blockedActorURL is the actor that the tests below block before calling Connect
const blockedActorURL = "https://evil.example/@bob"

// TestConnect_BlockedActorRefused proves a User cannot create a Following for an actor they have
// blocked, and that the refusal is a friendly 422 rather than the opaque 403 the rules client used to
// raise (which took down the whole enclosing form).
func TestConnect_BlockedActorRefused(t *testing.T) {

	userID := primitive.NewObjectID()

	store := &ruleStore{records: []model.RuleSummary{
		summaryRule(userID, model.RuleTypeActor, model.RuleActionBlock, blockedActorURL),
	}}

	ruleService, session := newRuleService(store)
	followingService := Following{ruleService: ruleService}

	following := model.NewFollowing()
	following.UserID = userID
	following.URL = blockedActorURL

	err := followingService.Connect(session, &following)

	require.NotNil(t, err)
	require.Equal(t, 422, derp.ErrorCode(err))
}

// TestConnect_AdminBlockRefused proves the gate honors ADMIN-tier rules too -- a server-policy block
// (stored against the nil UserID) still refuses the follow, so the reveal cannot be used to route
// around moderation the User does not control.
func TestConnect_AdminBlockRefused(t *testing.T) {

	store := &ruleStore{records: []model.RuleSummary{
		summaryRule(primitive.NilObjectID, model.RuleTypeActor, model.RuleActionBlock, blockedActorURL),
	}}

	ruleService, session := newRuleService(store)
	followingService := Following{ruleService: ruleService}

	following := model.NewFollowing()
	following.UserID = primitive.NewObjectID()
	following.URL = blockedActorURL

	err := followingService.Connect(session, &following)

	require.NotNil(t, err)
	require.Equal(t, 422, derp.ErrorCode(err))
}

// TestConnect_DomainBlockRefused proves the gate keys on the actor's DOMAIN as well as its URL, so a
// domain-wide block is not sidestepped by following one of its actors directly.
func TestConnect_DomainBlockRefused(t *testing.T) {

	userID := primitive.NewObjectID()

	store := &ruleStore{records: []model.RuleSummary{
		summaryRule(userID, model.RuleTypeDomain, model.RuleActionBlock, "evil.example"),
	}}

	ruleService, session := newRuleService(store)
	followingService := Following{ruleService: ruleService}

	following := model.NewFollowing()
	following.UserID = userID
	following.URL = blockedActorURL

	err := followingService.Connect(session, &following)

	require.NotNil(t, err)
	require.Equal(t, 422, derp.ErrorCode(err))
}

// TestConnect_MutedActorNotRefused is the counterpart to the reveal: a MUTE hides an actor's content
// but says nothing about whether the User may follow them. Before the reveal, the rules client
// refused this fetch outright and following a muted account was impossible. The gate must let it
// through -- proven here by reaching the (nil) activityService and panicking rather than returning.
func TestConnect_MutedActorNotRefused(t *testing.T) {

	userID := primitive.NewObjectID()

	store := &ruleStore{records: []model.RuleSummary{
		summaryRule(userID, model.RuleTypeActor, model.RuleActionMute, blockedActorURL),
	}}

	followingService, session := newConnectService(store, true)

	following := model.NewFollowing()
	following.UserID = userID
	following.URL = blockedActorURL

	require.Panics(t, func() {
		_ = followingService.Connect(session, &following) //nolint:errcheck // the panic IS the assertion
	})
}

// TestConnect_NoRulesNotRefused proves the gate is not a blanket refusal: with no rules at all, Connect
// proceeds to the actor fetch (again reaching the nil activityService).
func TestConnect_NoRulesNotRefused(t *testing.T) {

	followingService, session := newConnectService(&ruleStore{}, true)

	following := model.NewFollowing()
	following.UserID = primitive.NewObjectID()
	following.URL = blockedActorURL

	require.Panics(t, func() {
		_ = followingService.Connect(session, &following) //nolint:errcheck // the panic IS the assertion
	})
}

// TestConnect_AlreadyActivityPubShortCircuits proves the existing "already connected" guard still runs
// FIRST -- the new gate must not add a rules query to a call that returns immediately.
func TestConnect_AlreadyActivityPubShortCircuits(t *testing.T) {

	ruleService, session := newRuleService(&ruleStore{})
	followingService := Following{ruleService: ruleService}

	following := model.NewFollowing()
	following.UserID = primitive.NewObjectID()
	following.URL = blockedActorURL
	following.Method = model.FollowingMethodActivityPub

	require.Nil(t, followingService.Connect(session, &following))
}

// TestConnect_HealthyActivityPubShortCircuits proves that a healthy ActivityPub follow, in any
// status that does not show a problem, returns before the rules query and the network.
func TestConnect_HealthyActivityPubShortCircuits(t *testing.T) {

	for _, status := range []string{model.FollowingStatusSuccess, model.FollowingStatusLoading, model.FollowingStatusImportPending} {

		// Every service is nil, so reaching the rules query or the network would panic
		followingService := Following{}

		following := model.NewFollowing()
		following.UserID = primitive.NewObjectID()
		following.URL = blockedActorURL
		following.Method = model.FollowingMethodActivityPub
		following.Status = status

		require.Nil(t, followingService.Connect(nil, &following), status)
	}
}

// TestConnect_ProblemActivityPubReconnects proves that an ActivityPub follow showing a problem
// passes the "already connected" guard and goes on to fetch the actor (D5).
func TestConnect_ProblemActivityPubReconnects(t *testing.T) {

	for _, status := range []string{model.FollowingStatusFailure, model.FollowingStatusPaused, model.FollowingStatusGone} {

		followingService, session := newConnectService(&ruleStore{}, true)

		following := model.NewFollowing()
		following.UserID = primitive.NewObjectID()
		following.URL = "https://friend.example/@alice"
		following.Method = model.FollowingMethodActivityPub
		following.Status = status

		require.Panics(t, func() {
			_ = followingService.Connect(session, &following) //nolint:errcheck // the panic IS the assertion
		}, status)
	}
}

// TestConnect_ProblemActivityPubStillRefusesBlock proves the R11 gate covers a retry too
func TestConnect_ProblemActivityPubStillRefusesBlock(t *testing.T) {

	userID := primitive.NewObjectID()
	store := &ruleStore{records: []model.RuleSummary{
		summaryRule(userID, model.RuleTypeActor, model.RuleActionBlock, blockedActorURL),
	}}

	ruleService, session := newRuleService(store)
	followingService := Following{ruleService: ruleService}

	following := model.NewFollowing()
	following.UserID = userID
	following.URL = blockedActorURL
	following.Method = model.FollowingMethodActivityPub
	following.Status = model.FollowingStatusGone

	require.Equal(t, 422, derp.ErrorCode(followingService.Connect(session, &following)))
}

// TestConnect_HiddenProfileRefusesKnownActor proves that a hidden profile cannot reconnect a
// record already known to be an ActivityPub actor, and that nothing is fetched (BUG-159)
func TestConnect_HiddenProfileRefusesKnownActor(t *testing.T) {

	for _, status := range []string{model.FollowingStatusFailure, model.FollowingStatusPaused, model.FollowingStatusGone, model.FollowingStatusDoResume} {

		// activityService is nil, so a fetch would panic
		followingService, session := newConnectService(&ruleStore{}, false)

		following := model.NewFollowing()
		following.UserID = primitive.NewObjectID()
		following.URL = "https://friend.example/@alice"
		following.Method = model.FollowingMethodActivityPub
		following.Status = status

		err := followingService.Connect(session, &following)

		require.Equal(t, 422, derp.ErrorCode(err), status)
		require.Contains(t, derp.RootMessage(err), "Your profile is hidden", status)
	}
}

// TestConnect_HiddenProfileStillHonorsBlocks proves that a block is still reported as a block
// for a hidden profile, because the rules are checked first
func TestConnect_HiddenProfileStillHonorsBlocks(t *testing.T) {

	userID := primitive.NewObjectID()
	store := &ruleStore{records: []model.RuleSummary{
		summaryRule(userID, model.RuleTypeActor, model.RuleActionBlock, blockedActorURL),
	}}

	followingService, session := newConnectService(store, false)

	following := model.NewFollowing()
	following.UserID = userID
	following.URL = blockedActorURL

	err := followingService.Connect(session, &following)

	require.Equal(t, 422, derp.ErrorCode(err))
	require.Contains(t, derp.RootMessage(err), "blocked")
}

// TestIsSignatureRefusal names the answers a peer gives to a key it cannot fetch
func TestIsSignatureRefusal(t *testing.T) {

	require.True(t, isSignatureRefusal(derp.Unauthorized("test", "Unauthorized")))
	require.True(t, isSignatureRefusal(derp.Forbidden("test", "Forbidden")))
	require.False(t, isSignatureRefusal(derp.NotFound("test", "Not Found")))
	require.False(t, isSignatureRefusal(derp.Internal("test", "Internal")))
}

// newConnectService returns a Following service whose rules come from the store, and whose
// session loads every User as public or hidden.  activityService stays nil, so a fetch panics.
func newConnectService(store *ruleStore, isPublic bool) (Following, ruleSession) {

	ruleService, _ := newRuleService(store)
	userService := NewUser()

	followingService := Following{ruleService: ruleService, userService: &userService}
	session := ruleSession{store: userStore{ruleStore: store, isPublic: isPublic}}

	return followingService, session
}

// userStore is a ruleStore that also loads a User, public or hidden as it is told
type userStore struct {
	*ruleStore
	isPublic bool
}

// Load implements the data.Collection interface, loading the one User this store holds
func (store userStore) Load(_ exp.Expression, target data.Object, _ ...option.Option) error {

	user, isUser := target.(*model.User)

	if !isUser {
		return derp.Internal("service.userStore.Load", "Unexpected target type")
	}

	user.IsPublic = store.isPublic
	return nil
}
