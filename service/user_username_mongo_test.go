package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests run against the local replica set, because what they guard is a collation, and data-mock ignores collations

// storeUsernameTestUser writes one User with the provided username directly, bypassing User.Save
func storeUsernameTestUser(t *testing.T, session data.Session, username string, isOwner bool) model.User {

	t.Helper()

	user := model.NewUser()
	user.UserID = primitive.NewObjectID()
	user.Username = username
	user.EmailAddress = user.UserID.Hex() + "@example.test"
	user.ProfileURL = "https://example.test/@" + user.UserID.Hex()
	user.IsOwner = isOwner

	require.NoError(t, session.Collection("User").Save(&user, "test setup"))

	return user
}

// TestUser_ValidateUsername_RefusesCaseVariant pins BUG-006020: a username that differs from another
// User's only in letter case is refused, while a User may still change the case of their own
func TestUser_ValidateUsername_RefusesCaseVariant(t *testing.T) {

	_, session := newReplicaSetSession(t)
	service := &User{streamService: &Stream{}}

	alice := storeUsernameTestUser(t, session, "alice", false)

	// RULE: Another User cannot take the name in any letter case
	for _, username := range []string{"alice", "Alice", "ALICE", "aLiCe"} {
		err := service.ValidateUsername(session, primitive.NewObjectID(), username)
		require.True(t, derp.IsBadRequest(err), "username %q must be refused, not %v", username, err)
		require.Contains(t, derp.Message(err), "Username is already in use", "username %q", username)
	}

	// The User who holds the name may change its case
	require.NoError(t, service.ValidateUsername(session, alice.UserID, "Alice"))

	// A name that only begins the same way is free
	require.NoError(t, service.ValidateUsername(session, primitive.NewObjectID(), "Alicia"))
}

// TestUser_ValidateUsername_DeletedUserReleasesName confirms that a deleted User holds their name in no letter case
func TestUser_ValidateUsername_DeletedUserReleasesName(t *testing.T) {

	_, session := newReplicaSetSession(t)
	service := &User{streamService: &Stream{}}

	bob := storeUsernameTestUser(t, session, "bob", false)
	require.NoError(t, session.Collection("User").Delete(&bob, "test setup"))

	require.NoError(t, service.ValidateUsername(session, primitive.NewObjectID(), "Bob"))
}

// TestUser_CalcNewUsername_AvoidsCaseVariant confirms that a generated username, which is always lowercase,
// does not take an older User's mixed-case name
func TestUser_CalcNewUsername_AvoidsCaseVariant(t *testing.T) {

	_, session := newReplicaSetSession(t)
	service := &User{streamService: &Stream{}}

	storeUsernameTestUser(t, session, "Alice", false)

	user := model.NewUser()
	user.UserID = primitive.NewObjectID()
	user.DisplayName = "Alice"

	require.NoError(t, service.CalcNewUsername(session, &user))
	require.Regexp(t, `^alice\d{4}$`, user.Username)
}

// TestUser_ListUsernameOrOwner_AnyCase confirms that the owner sync finds a stored User whose name differs
// from the configured one only in letter case, along with every owner
func TestUser_ListUsernameOrOwner_AnyCase(t *testing.T) {

	_, session := newReplicaSetSession(t)
	service := &User{}

	ben := storeUsernameTestUser(t, session, "ben", false)
	carol := storeUsernameTestUser(t, session, "carol", true)
	storeUsernameTestUser(t, session, "dave", false)

	iterator, err := service.ListUsernameOrOwner(session, "BEN")
	require.NoError(t, err)

	found := make([]primitive.ObjectID, 0, 2)

	for user := model.NewUser(); iterator.Next(&user); user = model.NewUser() {
		found = append(found, user.UserID)
	}

	require.ElementsMatch(t, []primitive.ObjectID{ben.UserID, carol.UserID}, found)
}

// TestUser_SetOwner_MatchesStoredOwnerInAnyCase confirms that a configured owner whose name differs from the
// stored owner's only in letter case keeps that User as owner, and creates no second one
func TestUser_SetOwner_MatchesStoredOwnerInAnyCase(t *testing.T) {

	_, session := newReplicaSetSession(t)

	// A bare service, because a match saves nothing: reaching User.Save panics here
	service := &User{streamService: &Stream{}}

	ben := storeUsernameTestUser(t, session, "ben", true)

	owner := config.NewOwner()
	owner.Username = "Ben"
	owner.EmailAddress = "ben@example.test"

	var err error
	require.NotPanics(t, func() { err = service.SetOwner(session, owner) }, "a matching owner must not be saved")
	require.NoError(t, err)

	count, err := session.Collection("User").Count(exp.Equal("deleteDate", 0))
	require.NoError(t, err)
	require.Equal(t, int64(1), count, "no second owner may be created")

	stored := model.NewUser()
	require.NoError(t, service.LoadByID(session, ben.UserID, &stored))
	require.True(t, stored.IsOwner)
	require.Equal(t, "ben", stored.Username, "the stored letter case is kept")
}

// TestUser_QueryByUsernameOrEmail_SharedAddress pins BUG-006140: an address returns every User that holds it, in
// any letter case, and a username returns only its own User
func TestUser_QueryByUsernameOrEmail_SharedAddress(t *testing.T) {

	_, session := newReplicaSetSession(t)
	service := &User{}

	older := storeUsernameTestUser(t, session, "older", false)
	newer := storeUsernameTestUser(t, session, "newer", false)
	storeUsernameTestUser(t, session, "other", false)

	// Two Users share one address, stored in different letter case
	for _, user := range []*model.User{&older, &newer} {
		user.EmailAddress = "Shared@Example.test"
		require.NoError(t, session.Collection("User").Save(user, "test setup"))
	}

	collectIDs := func(users []model.User) []primitive.ObjectID {
		result := make([]primitive.ObjectID, 0, len(users))
		for _, user := range users {
			result = append(result, user.UserID)
		}
		return result
	}

	// An address finds every User that holds it, whatever its letter case
	users, err := service.QueryByUsernameOrEmail(session, "shared@example.test")
	require.NoError(t, err)
	require.ElementsMatch(t, []primitive.ObjectID{older.UserID, newer.UserID}, collectIDs(users))

	// A username finds only its own User
	users, err = service.QueryByUsernameOrEmail(session, "Newer")
	require.NoError(t, err)
	require.Equal(t, []primitive.ObjectID{newer.UserID}, collectIDs(users))

	// An address nobody holds, or an empty one, finds nothing
	for _, identifier := range []string{"nobody@example.test", ""} {
		users, err = service.QueryByUsernameOrEmail(session, identifier)
		require.NoError(t, err)
		require.Empty(t, users, "identifier %q", identifier)
	}
}
