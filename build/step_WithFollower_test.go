package build

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * In-Memory Fakes
 ******************************************/

// followerCriteriaSession is a data.Session that records the criteria of every Follower load
type followerCriteriaSession struct {
	data.Session
	collection *followerCriteriaCollection
}

// Collection returns the recording collection, whatever name is asked for
func (session followerCriteriaSession) Collection(_ string) data.Collection {
	return session.collection
}

// followerCriteriaCollection is a data.Collection whose Load records its criteria and finds nothing
type followerCriteriaCollection struct {
	data.Collection
	criteria []exp.Expression
}

// Load records the criteria and reports that no record matched
func (collection *followerCriteriaCollection) Load(criteria exp.Expression, _ data.Object, _ ...option.Option) error {
	collection.criteria = append(collection.criteria, criteria)
	return derp.NotFound("build.followerCriteriaCollection.Load", "Not found")
}

// newFollowerCriteriaSession returns a Follower service and a session that records every load
func newFollowerCriteriaSession() (*service.Follower, followerCriteriaSession) {
	followerService := service.NewFollower()
	return &followerService, followerCriteriaSession{collection: &followerCriteriaCollection{}}
}

// criteriaFieldEquals returns TRUE if the criteria contains an Equal predicate on field with value
func criteriaFieldEquals(criteria exp.Expression, field string, value any) bool {

	found := false

	criteria.Match(func(predicate exp.Predicate) bool {
		if (predicate.Field == field) && (predicate.Operator == exp.OperatorEqual) && (predicate.Value == value) {
			found = true
		}
		return true
	})

	return found
}

/******************************************
 * StepWithFollower.load
 ******************************************/

// TestStepWithFollower_Load_AdminRouteReachesOnlySearchSubscribers confirms the admin console
// loads by ID, scoped to Followers of the domain-wide search actor
func TestStepWithFollower_Load_AdminRouteReachesOnlySearchSubscribers(t *testing.T) {

	followerService, session := newFollowerCriteriaSession()
	followerID := primitive.NewObjectID()
	follower := model.NewFollower()

	err := StepWithFollower{}.load(session, followerService, true, followerID.Hex(), primitive.NilObjectID, "", &follower)

	require.True(t, derp.IsNotFound(err))
	require.Len(t, session.collection.criteria, 1)

	criteria := session.collection.criteria[0]
	require.True(t, criteriaFieldEquals(criteria, "_id", followerID))
	require.True(t, criteriaFieldEquals(criteria, "parentId", primitive.NilObjectID))
	require.True(t, criteriaFieldEquals(criteria, "type", model.FollowerTypeSearchDomain))
}

// TestStepWithFollower_Load_AdminRouteIgnoresTheSecret confirms a secret cannot widen an admin
// lookup beyond search subscribers
func TestStepWithFollower_Load_AdminRouteIgnoresTheSecret(t *testing.T) {

	followerService, session := newFollowerCriteriaSession()
	followerID := primitive.NewObjectID()
	follower := model.NewFollower()

	err := StepWithFollower{}.load(session, followerService, true, followerID.Hex(), primitive.NilObjectID, "some-secret", &follower)

	require.True(t, derp.IsNotFound(err))
	require.Len(t, session.collection.criteria, 1)
	require.True(t, criteriaFieldEquals(session.collection.criteria[0], "type", model.FollowerTypeSearchDomain))
}

// TestStepWithFollower_Load_AdminRouteRefusesMalformedIDs confirms that a token that is not an
// ObjectID never reaches the database
func TestStepWithFollower_Load_AdminRouteRefusesMalformedIDs(t *testing.T) {

	for _, token := range []string{"https://remote.social/@alice", "xyz", "0123456789abcdef0123456", "\xff\xfe"} {

		followerService, session := newFollowerCriteriaSession()
		follower := model.NewFollower()

		err := StepWithFollower{}.load(session, followerService, true, token, primitive.NilObjectID, "", &follower)

		require.Error(t, err, "token %q", token)
		require.Equal(t, 400, derp.ErrorCode(err), "token %q", token)
		require.Empty(t, session.collection.criteria, "token %q", token)
	}
}

// TestStepWithFollower_Load_UserRouteIsScopedToTheUser confirms a signed-in User's lookup is
// scoped to that User, and never to the search actor
func TestStepWithFollower_Load_UserRouteIsScopedToTheUser(t *testing.T) {

	followerService, session := newFollowerCriteriaSession()
	userID := primitive.NewObjectID()
	followerID := primitive.NewObjectID()
	follower := model.NewFollower()

	err := StepWithFollower{}.load(session, followerService, false, followerID.Hex(), userID, "", &follower)

	require.True(t, derp.IsNotFound(err))
	require.Len(t, session.collection.criteria, 1)

	criteria := session.collection.criteria[0]
	require.True(t, criteriaFieldEquals(criteria, "_id", followerID))
	require.True(t, criteriaFieldEquals(criteria, "parentId", userID))
	require.False(t, criteriaFieldEquals(criteria, "type", model.FollowerTypeSearchDomain))
}

// TestStepWithFollower_Load_AnonymousRouteIsRefused confirms that a non-admin lookup without a
// User or a secret never reaches the database
func TestStepWithFollower_Load_AnonymousRouteIsRefused(t *testing.T) {

	followerService, session := newFollowerCriteriaSession()
	follower := model.NewFollower()

	err := StepWithFollower{}.load(session, followerService, false, primitive.NewObjectID().Hex(), primitive.NilObjectID, "", &follower)

	require.Error(t, err)
	require.Equal(t, 403, derp.ErrorCode(err))
	require.Empty(t, session.collection.criteria)
}
