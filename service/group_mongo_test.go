package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/benpate/data"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestGroup_Delete_RemovesMembers confirms that deleting a Group takes its ID off every User who
// belongs to it, and changes no other membership.
func TestGroup_Delete_RemovesMembers(t *testing.T) {

	server, session := newReplicaSetSession(t)
	service := NewGroup()
	users := session.Collection("User")

	// Two Groups, so that the test can tell a precise removal from a careless one
	deleted := model.NewGroup()
	deleted.Label = "Deleted"
	require.NoError(t, service.Save(session, &deleted, "test"))

	kept := model.NewGroup()
	kept.Label = "Kept"
	require.NoError(t, service.Save(session, &kept, "test"))

	saveUser := func(username string, groupIDs ...primitive.ObjectID) model.User {
		user := model.NewUser()
		user.Username = username
		user.GroupIDs = id.Slice(groupIDs)
		require.NoError(t, users.Save(&user, "test"))
		return user
	}

	onlyDeleted := saveUser("only-deleted", deleted.GroupID)
	both := saveUser("both", deleted.GroupID, kept.GroupID)
	onlyKept := saveUser("only-kept", kept.GroupID)

	// Production deletes a Group inside the transaction of the request that asked for it
	_, err := server.WithTransaction(session.Context(), func(session data.Session) (any, error) {
		return nil, service.Delete(session, &deleted, "test")
	})
	require.NoError(t, err)

	groupsOf := func(user model.User) id.Slice {
		result := model.NewUser()
		require.NoError(t, users.Load(exp.Equal("_id", user.UserID), &result))
		return result.GroupIDs
	}

	require.Empty(t, groupsOf(onlyDeleted), "a deleted Group must not stay on its members")
	require.Equal(t, id.Slice{kept.GroupID}, groupsOf(both), "another Group must survive")
	require.Equal(t, id.Slice{kept.GroupID}, groupsOf(onlyKept), "a User outside the deleted Group must not change")
}

// TestGroup_Delete_ReportsAFailedRemoval confirms that a Group whose members cannot be removed
// returns an error, so that the caller's transaction keeps the Group.
func TestGroup_Delete_ReportsAFailedRemoval(t *testing.T) {

	service := NewGroup()
	group := model.NewGroup()

	require.Error(t, service.Delete(brokenSession{writable: map[string]bool{"Group": true}}, &group, "test"))
}
