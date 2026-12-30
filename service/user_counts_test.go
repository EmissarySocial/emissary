package service

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// svcaPlainSession is a svcaSession outside a transaction, so its context carries no post-commit spool
type svcaPlainSession struct {
	svcaSession
}

// Context returns the context of the real session, without the spool
func (session svcaPlainSession) Context() context.Context {
	return session.Session.Context()
}

// TestUser_Counts_InTransaction confirms that each count, inside a transaction, writes nothing and
// queues one recount that names the User
func TestUser_Counts_InTransaction(t *testing.T) {

	test := newSvcaUserTest(t)
	test.service.hostname = "example.com"
	user := test.save(t, "sarah", nil)

	// Nothing may be read or written before the commit
	test.session.failAll("Follower").failAll("Following").failAll("Rule").failAll("User")

	require.NoError(t, test.service.CalcFollowerCount(test.session, user.UserID))
	require.NoError(t, test.service.CalcFollowingCount(test.session, user.UserID))
	require.NoError(t, test.service.CalcRuleCount(test.session, user.UserID))

	tasks := test.session.drainTasks()
	require.Len(t, tasks, 3)

	// One signature, so that the queue merges them
	for _, task := range tasks {
		require.Equal(t, TaskRecountUser, task.Name)
		require.Equal(t, mapof.Any{"hostname": "example.com", "userId": user.UserID.Hex()}, task.Arguments)
		require.Equal(t, RecountUserSignature(user.UserID), task.Signature)
	}

	require.NotEqual(t, RecountUserSignature(user.UserID), RecountUserSignature(primitive.NewObjectID()))

	// The zero ID names no User
	require.NoError(t, test.service.CalcFollowerCount(test.session, primitive.NilObjectID))
	require.NoError(t, test.service.CalcFollowingCount(test.session, primitive.NilObjectID))
	require.NoError(t, test.service.CalcRuleCount(test.session, primitive.NilObjectID))
	require.Empty(t, test.session.taskNames())
}

// TestPauseRecounts confirms that a paused session neither counts nor queues, keeps the rest of its
// context, and leaves the original session alone
func TestPauseRecounts(t *testing.T) {

	test := newSvcaUserTest(t)
	user := test.save(t, "sarah", nil)
	paused := pauseRecounts(test.session)

	require.NoError(t, test.service.CalcFollowerCount(paused, user.UserID))
	require.NoError(t, test.service.CalcFollowingCount(paused, user.UserID))
	require.NoError(t, test.service.CalcRuleCount(paused, user.UserID))
	require.Empty(t, test.session.taskNames())

	// Other tasks still wait for the commit
	require.NotNil(t, postcommit.From(paused.Context()))
	postcommit.Publish(paused, nil, "Another-Task", nil)
	require.Equal(t, []string{"Another-Task"}, test.session.taskNames())

	require.NoError(t, test.service.CalcFollowerCount(test.session, user.UserID))
	require.Equal(t, []string{TaskRecountUser}, test.session.taskNames())
}

// TestUser_DeleteOwnedRecords_Counts confirms that a User's counts are corrected at once outside a transaction
func TestUser_DeleteOwnedRecords_Counts(t *testing.T) {

	test := newSvcaUserTest(t)
	test.service.followerService.userService = test.service
	user := test.save(t, "sarah", nil)

	for range 3 {
		follower := model.NewFollower()
		follower.ParentID = user.UserID
		follower.ParentType = model.FollowerTypeUser
		require.NoError(t, test.session.Collection("Follower").Save(&follower, "test setup"))
	}

	session := svcaPlainSession{test.session}
	require.NoError(t, test.service.Recount(session, user.UserID))
	require.Equal(t, 3, test.stored(t, user.UserID).FollowerCount)

	require.NoError(t, test.service.DeleteOwnedRecords(session, user.UserID, "moved"))
	require.Zero(t, test.stored(t, user.UserID).FollowerCount)
}

// TestUser_Recount_DatabaseErrors verifies that each failure inside Recount is wrapped and returned
func TestUser_Recount_DatabaseErrors(t *testing.T) {

	test := newSvcaUserTest(t)
	user := test.save(t, "sarah", nil)

	for _, collection := range []string{"Follower", "Following", "Rule"} {
		t.Run(collection, func(t *testing.T) {
			test.session.fail(collection + ".Count")
			defer test.session.heal()
			err := test.service.Recount(test.session, user.UserID)
			svcaRequireFault(t, err)
			require.Equal(t, "service.User.Recount", derp.Location(err))
		})
	}

	t.Run("a database that is not MongoDB", func(t *testing.T) {
		require.Error(t, test.service.Recount(svcaMemory(t), user.UserID))
	})
}
