package service

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/derp"
	"github.com/benpate/derp/reporters"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// newTestRegistrationTxn returns a transaction that passes IsValid
func newTestRegistrationTxn() model.RegistrationTxn {

	result := model.NewRegistrationTxn()
	result.DisplayName = "Ada Lovelace"
	result.EmailAddress = "ada@example.com"
	result.Username = "ada"

	return result
}

// newEmptySession returns a session on an empty in-memory database
func newEmptySession(t *testing.T) data.Session {

	t.Helper()

	session, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)

	return session
}

// TestRegistration_SetUserData_PasswordIsNeverSet lets a Template list "password" without
// reporting it, while a welcome token can no longer carry one (BUG-006027)
func TestRegistration_SetUserData_PasswordIsNeverSet(t *testing.T) {

	reporter := &capturingReporter{}
	derp.SetReporters(reporter)
	t.Cleanup(func() { derp.SetReporters(reporters.JSON{}) })

	service := Registration{}
	readOnlyDomain := model.NewDomain()
	user := model.NewUser()

	require.NoError(t, service.setUserData(newEmptySession(t), nil, &readOnlyDomain, &user, newTestRegistrationTxn(), []string{"password"}))

	require.Empty(t, user.Password)
	require.Empty(t, reporter.errors, "a Template that still lists \"password\" is not an error")
}

// TestRegistration_SetUserData_CopiesOnlyAllowedFields copies the listed fields, and reports a name it does not know
func TestRegistration_SetUserData_CopiesOnlyAllowedFields(t *testing.T) {

	reporter := &capturingReporter{}
	derp.SetReporters(reporter)
	t.Cleanup(func() { derp.SetReporters(reporters.JSON{}) })

	service := Registration{}
	readOnlyDomain := model.NewDomain()
	user := model.NewUser()

	txn := newTestRegistrationTxn()
	txn.StateID = "not-allowed"

	require.NoError(t, service.setUserData(newEmptySession(t), nil, &readOnlyDomain, &user, txn, []string{"displayName", "emailAddress", "username", "unknown-field"}))

	require.Equal(t, "Ada Lovelace", user.DisplayName)
	require.Equal(t, "ada@example.com", user.EmailAddress)
	require.Equal(t, "ada", user.Username)
	require.Empty(t, user.StateID, "stateId is not in the allowed list")
	require.Len(t, reporter.errors, 1, "an unknown field name is reported")
}

// TestNewRegisteredUser_TakesTheTokenUserID gives the new User the ID its welcome token carries,
// so that MongoDB's unique _id refuses a second use of the token
func TestNewRegisteredUser_TakesTheTokenUserID(t *testing.T) {

	txn := newTestRegistrationTxn()

	user, err := newRegisteredUser(txn)

	require.NoError(t, err)
	require.Equal(t, txn.UserID, user.UserID.Hex())
	require.True(t, user.IsNew())
	require.NotNil(t, user.MapIDs, "the rest of the User is initialized by model.NewUser")
}

// TestNewRegisteredUser_RefusesAnInvalidUserID answers 400 for a UserID that is not an ObjectID
func TestNewRegisteredUser_RefusesAnInvalidUserID(t *testing.T) {

	for _, userID := range []string{"", "abc", "zzzzzzzzzzzzzzzzzzzzzzzz", primitive.NilObjectID.Hex() + "00"} {

		txn := newTestRegistrationTxn()
		txn.UserID = userID

		_, err := newRegisteredUser(txn)
		require.Error(t, err, userID)
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err), userID)
	}
}

// TestRegistration_Validate_RefusesAWrongSecret refuses a form without the Domain's secret, and
// names neither the typed secret nor the Domain's in the error
func TestRegistration_Validate_RefusesAWrongSecret(t *testing.T) {

	service := Registration{}
	userService := NewUser()
	session := newEmptySession(t)
	readOnlyDomain := model.NewDomain()
	readOnlyDomain.RegistrationData["secret"] = "open-sesame"

	for _, typed := range []string{"", "wrong-guess", "open-sesame "} {

		txn := newTestRegistrationTxn()
		txn.Secret = typed

		// Everything but the secret would pass against this empty database
		err := service.Validate(session, &userService, &readOnlyDomain, txn)

		require.Error(t, err, typed)
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err), typed)
		secretcheck.RequireAbsent(t, err, "open-sesame")

		if typed != "" {
			secretcheck.RequireAbsent(t, err, typed)
		}
	}
}

// TestRegistration_Validate_RequiresTheTerms refuses a form that leaves a Terms of Service box
// unticked, with a message the form can show
func TestRegistration_Validate_RequiresTheTerms(t *testing.T) {

	service := Registration{}
	userService := NewUser()
	session := newEmptySession(t)
	readOnlyDomain := model.NewDomain()
	readOnlyDomain.RegistrationData["terms1"] = "I am over 18"
	readOnlyDomain.RegistrationData["terms2"] = "I accept the code of conduct"

	// Leave the second box unticked
	txn := newTestRegistrationTxn()
	txn.Terms1 = "on"

	err := service.Validate(session, &userService, &readOnlyDomain, txn)
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
	require.Equal(t, "Please accept the Terms of Service to register.", derp.RootMessage(err))

	// Tick both boxes
	txn.Terms2 = "on"
	require.NoError(t, service.Validate(session, &userService, &readOnlyDomain, txn))
}

// TestRegistration_Validate_NoTermsToAccept passes a form when the Domain sets no Terms of Service
func TestRegistration_Validate_NoTermsToAccept(t *testing.T) {

	service := Registration{}
	userService := NewUser()
	session := newEmptySession(t)
	readOnlyDomain := model.NewDomain()

	require.NoError(t, service.Validate(session, &userService, &readOnlyDomain, newTestRegistrationTxn()))
}

// TestRegistration_ValidateSigned_RefusesAnInvalidTransaction answers 400 for a transaction missing a valid field
func TestRegistration_ValidateSigned_RefusesAnInvalidTransaction(t *testing.T) {

	service := Registration{}
	userService := NewUser()

	txn := newTestRegistrationTxn()
	txn.EmailAddress = "not-an-address"

	err := service.ValidateSigned(newEmptySession(t), &userService, txn)

	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
}

// TestRegistration_ValidateSigned_UsernameMaxLength refuses a username longer than the User schema
// stores, before a welcome email can promise it, and accepts one at the limit
func TestRegistration_ValidateSigned_UsernameMaxLength(t *testing.T) {

	service := Registration{}
	userService := NewUser()

	txn := newTestRegistrationTxn()
	txn.Username = strings.Repeat("a", model.UsernameMaxLength)
	require.NoError(t, service.ValidateSigned(newEmptySession(t), &userService, txn))

	txn.Username = strings.Repeat("a", model.UsernameMaxLength+1)
	err := service.ValidateSigned(newEmptySession(t), &userService, txn)

	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
	require.Equal(t, usernameTooLongMessage, derp.RootMessage(err))
}

// TestRegistration_GroupLists_SkipEmptyTokens ignores the empty entry that a stray comma leaves,
// rather than joining a Group saved with no token or refusing the registration
func TestRegistration_GroupLists_SkipEmptyTokens(t *testing.T) {

	publishers := newTestGroup("Publishers", "")
	members := newTestGroup("Members", "members")
	session := groupSession{collection: groupCollection{records: []model.Group{publishers, members}}}
	groupService := NewGroup()
	service := Registration{}

	// Adding joins only the named Group
	user := model.NewUser()
	require.NoError(t, service.addGroups(session, &groupService, &user, "members,"))
	require.Equal(t, id.Slice{members.GroupID}, user.GroupIDs)

	// Removing leaves only the named Group
	user.AddGroup(publishers.GroupID)
	require.NoError(t, service.removeGroups(session, &groupService, &user, ", members"))
	require.Equal(t, id.Slice{publishers.GroupID}, user.GroupIDs)

	// A list that names nothing changes nothing
	require.NoError(t, service.addGroups(session, &groupService, &user, " , ,"))
	require.Equal(t, id.Slice{publishers.GroupID}, user.GroupIDs)
}

// TestRegistration_GroupLists_RefuseAMissingGroup refuses a token that names no Group
func TestRegistration_GroupLists_RefuseAMissingGroup(t *testing.T) {

	session := groupSession{collection: groupCollection{}}
	groupService := NewGroup()
	service := Registration{}
	user := model.NewUser()

	require.True(t, derp.IsNotFound(service.addGroups(session, &groupService, &user, "missing")))
	require.True(t, derp.IsNotFound(service.removeGroups(session, &groupService, &user, "missing")))
	require.Empty(t, user.GroupIDs)
}
