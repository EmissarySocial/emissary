package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests cover the rule that a Privilege names only a Circle its own User owns (BUG-309).
// They reuse the Circle fakes from circle_test.go, whose Save fails, so a save that got past
// the rule would answer with an internal error.

// newPrivilegeCircleService returns a Privilege service whose Circle lookups read the provided Circles
func newPrivilegeCircleService(circles ...model.Circle) (*Privilege, circleSession) {

	circleService, session := newCircleService(circles...)

	service := NewPrivilege()
	service.circleService = circleService

	return &service, session
}

// newTestMembership returns a Privilege that makes an Identity a member of the provided Circle
func newTestMembership(userID primitive.ObjectID, circleID primitive.ObjectID, name string) model.Privilege {

	privilege := model.NewPrivilege()
	privilege.UserID = userID
	privilege.IdentityID = primitive.NewObjectID()
	privilege.CircleID = circleID
	privilege.Name = name
	privilege.IdentifierType = model.IdentifierTypeEmail
	privilege.IdentifierValue = "member@example.com"

	return privilege
}

// A new membership in the User's own Circle is accepted, and takes the Circle's name.
func TestPrivilege_ValidateCircle_OwnCircle(t *testing.T) {

	userID := primitive.NewObjectID()
	circle := newTestCircle(userID, "Friends")
	service, session := newPrivilegeCircleService(circle)

	privilege := newTestMembership(userID, circle.CircleID, "")

	require.NoError(t, service.validateCircle(session, &privilege))
	require.Equal(t, "Friends", privilege.Name)
}

// A named membership in the User's own Circle picks up the Circle's new name.
func TestPrivilege_ValidateCircle_RefreshesName(t *testing.T) {

	userID := primitive.NewObjectID()
	circle := newTestCircle(userID, "Close Friends")
	service, session := newPrivilegeCircleService(circle)

	privilege := newTestMembership(userID, circle.CircleID, "Friends")

	require.NoError(t, service.validateCircle(session, &privilege))
	require.Equal(t, "Close Friends", privilege.Name)
}

// Another User's Circle is refused, whether or not the membership already has a name.
func TestPrivilege_ValidateCircle_OtherUsersCircle(t *testing.T) {

	attackerID := primitive.NewObjectID()
	victimCircle := newTestCircle(primitive.NewObjectID(), "Paid Members")

	for _, name := range []string{"", "My Own Circle"} {

		service, session := newPrivilegeCircleService(newTestCircle(attackerID, "My Own Circle"), victimCircle)
		privilege := newTestMembership(attackerID, victimCircle.CircleID, name)

		err := service.validateCircle(session, &privilege)

		require.Error(t, err, "name: %q", name)
		require.True(t, derp.IsNotFound(err), "name: %q", name)
		require.Equal(t, name, privilege.Name, "the victim's Circle must not be copied onto the Privilege")
	}
}

// A Circle that does not exist is refused the same way as one that belongs to someone else.
func TestPrivilege_ValidateCircle_MissingCircle(t *testing.T) {

	userID := primitive.NewObjectID()
	service, session := newPrivilegeCircleService(newTestCircle(userID, "Friends"))

	privilege := newTestMembership(userID, primitive.NewObjectID(), "Friends")

	require.True(t, derp.IsNotFound(service.validateCircle(session, &privilege)))
}

// A Privilege with no Circle and no Product needs no lookup.
func TestPrivilege_ValidateCircle_NoCircle(t *testing.T) {

	service, session := newPrivilegeCircleService()
	privilege := newTestMembership(primitive.NewObjectID(), primitive.NilObjectID, "")

	require.NoError(t, service.validateCircle(session, &privilege))
	require.True(t, privilege.CircleID.IsZero())
}

// Save refuses a named membership that was repointed at another User's Circle, before it writes.
func TestPrivilege_Save_OtherUsersCircle(t *testing.T) {

	attackerID := primitive.NewObjectID()
	victimCircle := newTestCircle(primitive.NewObjectID(), "Paid Members")
	service, session := newPrivilegeCircleService(newTestCircle(attackerID, "My Own Circle"), victimCircle)

	privilege := newTestMembership(attackerID, victimCircle.CircleID, "My Own Circle")

	err := service.Save(session, &privilege, "test")

	// The fake's Save answers with an internal error, so NotFound proves that nothing was written.
	require.Error(t, err)
	require.True(t, derp.IsNotFound(err))
	require.NotContains(t, derp.Details(err), privilege.IdentifierValue)
}
