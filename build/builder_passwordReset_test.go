package build

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestPasswordReset_IsInvitation verifies that only the holder of a valid code learns that a
// stored User has no password
func TestPasswordReset_IsInvitation(t *testing.T) {

	// test checks one User, visited with the provided code
	test := func(name string, password string, stored bool, code string, expected bool) {
		t.Run(name, func(t *testing.T) {

			user := model.NewUser()
			user.Password = password
			user.PasswordReset = model.PasswordReset{AuthCode: "valid-code", ExpireDate: time.Now().Add(time.Hour).Unix()}

			if stored {
				user.UserID = primitive.NewObjectID()
				user.CreateDate = 1
			}

			require.Equal(t, expected, newPasswordResetForCode(t, user, code).IsInvitation())
		})
	}

	test("a stored User with no password", "", true, "valid-code", true)
	test("a stored User with a password", "$2a$12$hash", true, "valid-code", false)
	test("a User who was not found", "", false, "valid-code", false)
	test("a User who was not found, with a password", "$2a$12$hash", false, "valid-code", false)
	test("a stored User with no password, visited with a wrong code", "", true, "guessed", false)
	test("a stored User with no password, visited with no code", "", true, "", false)
}

// TestPasswordReset_IsInvitation_ExpiredCode verifies that an expired code reveals nothing
func TestPasswordReset_IsInvitation_ExpiredCode(t *testing.T) {

	user := model.NewUser()
	user.UserID = primitive.NewObjectID()
	user.CreateDate = 1
	user.PasswordReset = model.PasswordReset{AuthCode: "valid-code", ExpireDate: time.Now().Add(-time.Hour).Unix()}

	require.False(t, newPasswordResetForCode(t, user, "valid-code").IsInvitation())
}

// newPasswordResetForCode returns a PasswordReset for the provided User, reached with the provided code
func newPasswordResetForCode(t *testing.T, user model.User, code string) PasswordReset {

	request, err := http.NewRequest(http.MethodGet, "https://example.com/signin/reset-code?"+url.Values{"code": {code}}.Encode(), nil)
	require.NoError(t, err)

	return PasswordReset{
		_user: user,
		Theme: Theme{Common: Common{_request: request}},
	}
}

// TestPasswordReset_PasswordPolicy verifies that the reset page publishes the server's password policy
func TestPasswordReset_PasswordPolicy(t *testing.T) {

	factory := stubPasswordFactory{steranko: newFastSteranko()}
	builder := PasswordReset{Theme: Theme{Common: Common{_factory: factory}}}

	policy := builder.PasswordPolicy()

	require.Equal(t, 8, policy.MinLength)
	require.Equal(t, []string{"Must be at least 8 characters long"}, policy.Descriptions)
}
