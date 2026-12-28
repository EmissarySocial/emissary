package service

import (
	"context"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// These tests trace a welcome token against the local replica set, because the replay guard
// is MongoDB's unique _id, which no fake collection enforces (BUG-006027).

// TestRegistrationTrace_FreshTokenIsAccepted accepts a token whose User does not exist yet,
// through both the form's check and the signed token's
func TestRegistrationTrace_FreshTokenIsAccepted(t *testing.T) {

	_, session := newReplicaSetSession(t)
	userService := NewUser()
	service := Registration{}

	readOnlyDomain := model.NewDomain()
	readOnlyDomain.RegistrationData["secret"] = "open-sesame"

	txn := newTestRegistrationTxn()
	txn.Secret = "open-sesame"

	require.NoError(t, service.Validate(session, &userService, &readOnlyDomain, txn))
	require.NoError(t, service.ValidateSigned(session, &userService, txn))
}

// TestRegistrationTrace_ReplayAfterRenameIsRefused spends a token, renames the User it created,
// and replays it. Before BUG-006027 the User took a fresh ID, so the replay created a second account
func TestRegistrationTrace_ReplayAfterRenameIsRefused(t *testing.T) {

	_, session := newReplicaSetSession(t)
	userService := NewUser()
	service := Registration{}
	txn := newTestRegistrationTxn()

	// Spend the token, then rename the User it created
	user, err := newRegisteredUser(txn)
	require.NoError(t, err)

	user.EmailAddress = txn.EmailAddress
	user.Username = "ada-renamed"
	require.NoError(t, session.Collection("User").Save(&user, "Fixture"))

	// Replay the token
	err = service.ValidateSigned(session, &userService, txn)

	require.Error(t, err)
	require.Equal(t, "UserID already exists. Please try again.", derp.RootMessage(err))
}

// TestRegistrationTrace_TakenUsernameIsRefused refuses a token whose username another User holds
func TestRegistrationTrace_TakenUsernameIsRefused(t *testing.T) {

	_, session := newReplicaSetSession(t)
	userService := NewUser()
	service := Registration{}
	txn := newTestRegistrationTxn()

	other := model.NewUser()
	other.EmailAddress = "someone@example.com"
	other.Username = "ADA"
	require.NoError(t, session.Collection("User").Save(&other, "Fixture"))

	err := service.ValidateSigned(session, &userService, txn)

	require.Error(t, err)
	require.Equal(t, "Username taken. Please choose again.", derp.RootMessage(err))
}

// TestRegistrationTrace_TwoServersCannotSpendOneToken clicks one link on two servers that share
// nothing but the database. Both pass validation, and the unique _id lets only one insert land
func TestRegistrationTrace_TwoServersCannotSpendOneToken(t *testing.T) {

	firstSession, secondSession := newTwoServerSessions(t)
	userService := NewUser()
	service := Registration{}
	txn := newTestRegistrationTxn()

	// Both servers read before either writes
	require.NoError(t, service.ValidateSigned(firstSession, &userService, txn))
	require.NoError(t, service.ValidateSigned(secondSession, &userService, txn))

	// Both servers build the User from the same token
	firstUser, err := newRegisteredUser(txn)
	require.NoError(t, err)
	firstUser.EmailAddress = txn.EmailAddress
	firstUser.Username = txn.Username

	secondUser, err := newRegisteredUser(txn)
	require.NoError(t, err)
	secondUser.EmailAddress = txn.EmailAddress
	secondUser.Username = txn.Username

	// Only one insert lands
	require.NoError(t, firstSession.Collection("User").Save(&firstUser, "First server"))
	require.Error(t, secondSession.Collection("User").Save(&secondUser, "Second server"))

	count, err := firstSession.Collection("User").Count(exp.Equal("_id", firstUser.UserID))
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
}

// newTwoServerSessions returns sessions on one throwaway database through two separate clients,
// the way two Emissary servers behind a load balancer reach it
func newTwoServerSessions(t *testing.T) (data.Session, data.Session) {

	t.Helper()

	firstDatabase := newDomainTestDatabase(t)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(domainTestConnection))
	require.NoError(t, err)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.Disconnect(ctx) // A connection closed by process exit is harmless
	})

	secondDatabase := client.Database(firstDatabase.Name())

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	firstSession, err := mongodb.NewServer(firstDatabase).Session(ctx)
	require.NoError(t, err)

	secondSession, err := mongodb.NewServer(secondDatabase).Session(ctx)
	require.NoError(t, err)

	return firstSession, secondSession
}
