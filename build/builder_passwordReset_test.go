package build

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestPasswordReset_IsInvitation verifies that only a stored User with no password is an invitee
func TestPasswordReset_IsInvitation(t *testing.T) {

	// test checks one User
	test := func(name string, password string, stored bool, expected bool) {
		t.Run(name, func(t *testing.T) {

			user := model.NewUser()
			user.Password = password

			if stored {
				user.UserID = primitive.NewObjectID()
				user.CreateDate = 1
			}

			require.Equal(t, expected, PasswordReset{_user: user}.IsInvitation())
		})
	}

	test("a stored User with no password", "", true, true)
	test("a stored User with a password", "$2a$12$hash", true, false)
	test("a User who was not found", "", false, false)
	test("a User who was not found, with a password", "$2a$12$hash", false, false)
}
