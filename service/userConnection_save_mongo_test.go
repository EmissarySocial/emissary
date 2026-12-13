package service

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/data"
	"github.com/benpate/delta"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// newSpooledReplicaSetSession returns a session on the local replica set whose published tasks are
// held in the returned spool, as they are inside a request's transaction
func newSpooledReplicaSetSession(t *testing.T) (data.Server, data.Session, *postcommit.Tasks) {

	t.Helper()

	server, _ := newReplicaSetSession(t)
	tasks := postcommit.NewTasks()

	session, err := server.Session(postcommit.WithContext(context.Background(), tasks))
	require.NoError(t, err)
	t.Cleanup(session.Close)

	return server, session, tasks
}

// newSaveTestConnection returns a new Mailchimp connection as the settings form posts it
func newSaveTestConnection(isActive bool) model.UserConnection {

	userConnection := model.NewUserConnection()
	userConnection.UserID = primitive.NewObjectID()
	userConnection.Type = model.UserConnectionTypeMailchimp
	userConnection.IsActive.Set(isActive)
	userConnection.Vault.SetString(model.UserConnectionVaultAPIKey, " "+testMailchimpCredential+" ")
	userConnection.Data.SetString(model.UserConnectionDataCenter, " us6 ")

	return userConnection
}

// loadSaveTestConnection reads a connection back through the service, as the next request would
func loadSaveTestConnection(t *testing.T, service *UserConnection, session data.Session, userConnectionID primitive.ObjectID) model.UserConnection {

	t.Helper()

	result := model.NewUserConnection()
	require.NoError(t, service.Load(session, exp.Equal("_id", userConnectionID), &result))

	return result
}

// TestUserConnection_Save_QueuesTheConnectTask confirms a save writes the record, reaches no
// remote service, and leaves the work to a task named by ID
func TestUserConnection_Save_QueuesTheConnectTask(t *testing.T) {

	_, session, tasks := newSpooledReplicaSetSession(t)
	service := UserConnection{encryptionKey: testDomainCipher, host: "https://example.com"}

	// A connection refused earlier, then saved with a new key, says nothing until the task answers
	userConnection := newSaveTestConnection(true)
	userConnection.StateMessage = "An old answer"

	// The data center resolves nowhere, so any network call would fail the save
	require.NoError(t, service.Save(session, &userConnection, "test"))

	spooled := tasks.Drain()
	require.Len(t, spooled, 1)
	require.Equal(t, TaskUserConnectionConnect, spooled[0].Name)
	require.Equal(t, userConnection.UserConnectionID.Hex(), spooled[0].Arguments.GetString("userConnectionId"))
	require.Equal(t, "example.com", spooled[0].Arguments.GetString("hostname"))
	require.Len(t, spooled[0].Arguments, 2, "a task names its record by ID and carries nothing else")

	stored := loadSaveTestConnection(t, &service, session, userConnection.UserConnectionID)
	require.Equal(t, model.UserConnectionStatePending, stored.StateID.Value())
	require.Empty(t, stored.StateMessage, "the settings page waits for the task")
	require.True(t, stored.IsConnecting())
	require.Equal(t, "us6", stored.Data.GetString(model.UserConnectionDataCenter), "values are stored trimmed")

	apiKey, err := service.mailchimp_apiKey(&stored)
	require.NoError(t, err)
	require.Equal(t, testMailchimpCredential, apiKey)

	// The secret commits with the save, so every connect task builds the same address (BUG-006213)
	vault, err := service.DecryptVault(&stored, model.UserConnectionVaultWebhookSecret)
	require.NoError(t, err)
	require.Len(t, vault.GetString(model.UserConnectionVaultWebhookSecret), mailchimpWebhookSecretLength)
}

// TestUserConnection_Save_SwitchingOffStopsTheSyncAtOnce confirms a paused connection reads as not
// ready before its task runs
func TestUserConnection_Save_SwitchingOffStopsTheSyncAtOnce(t *testing.T) {

	_, session, tasks := newSpooledReplicaSetSession(t)
	service := UserConnection{encryptionKey: testDomainCipher}

	userConnection := newSaveTestConnection(true)
	userConnection.StateID.Set(model.UserConnectionStateReady)
	userConnection.Data.SetString(model.UserConnectionDataAudienceID, "abc123")
	require.NoError(t, service.Save(session, &userConnection, "test"))
	tasks.Drain()

	stored := loadSaveTestConnection(t, &service, session, userConnection.UserConnectionID)
	stored.IsActive.Set(false)
	require.NoError(t, service.Save(session, &stored, "test"))

	require.Len(t, tasks.Drain(), 1, "the task removes what was installed")

	paused := loadSaveTestConnection(t, &service, session, userConnection.UserConnectionID)
	require.Equal(t, model.UserConnectionStatePending, paused.StateID.Value())
	require.False(t, paused.IsReady())

	// A connection that was already off has nothing to install or remove
	paused.Data.SetString(model.UserConnectionDataTag, "Newsletter")
	require.NoError(t, service.Save(session, &paused, "test"))
	require.Empty(t, tasks.Drain())
}

// TestUserConnection_Save_RefusesMalformedValues confirms a value that would become a hostname is
// checked before anything is stored or queued
func TestUserConnection_Save_RefusesMalformedValues(t *testing.T) {

	_, session, tasks := newSpooledReplicaSetSession(t)
	service := UserConnection{encryptionKey: testDomainCipher}

	userConnection := newSaveTestConnection(true)
	userConnection.Data.SetString(model.UserConnectionDataCenter, "evil.example/")

	err := service.Save(session, &userConnection, "test")

	require.Error(t, err)
	require.True(t, derp.IsValidation(err), "the form shows the User what to fix")
	require.Empty(t, tasks.Drain())

	stored := model.NewUserConnection()
	require.True(t, derp.IsNotFound(service.Load(session, exp.Equal("_id", userConnection.UserConnectionID), &stored)))
}

// TestUserConnection_Connect_RemovesAPausedConnection runs the task for a connection that was
// switched off, which reaches Mailchimp only when a webhook was installed
func TestUserConnection_Connect_RemovesAPausedConnection(t *testing.T) {

	_, session, _ := newSpooledReplicaSetSession(t)
	service := UserConnection{encryptionKey: testDomainCipher}

	userConnection := newSaveTestConnection(false)
	userConnection.Data.SetString(model.UserConnectionDataWebhookID, "wh1")
	require.NoError(t, service.Save(session, &userConnection, "test"))

	require.NoError(t, service.Connect(session, userConnection.UserConnectionID))

	stored := loadSaveTestConnection(t, &service, session, userConnection.UserConnectionID)
	require.Equal(t, model.UserConnectionStatePending, stored.StateID.Value())
	require.False(t, stored.HasWebhook())
	require.False(t, stored.IsConnecting())
}

// TestUserConnection_Connect_DeletedConnectionEndsQuietly confirms a task whose connection was
// deleted since its save succeeds without doing anything
func TestUserConnection_Connect_DeletedConnectionEndsQuietly(t *testing.T) {

	_, session, _ := newSpooledReplicaSetSession(t)
	service := UserConnection{encryptionKey: testDomainCipher}

	require.NoError(t, service.Connect(session, primitive.NewObjectID()))
}

// TestUserConnection_Connect_StateIsJudgedBySave confirms the task's outcome passes the same
// state rules as every other write
func TestUserConnection_Connect_StateIsJudgedBySave(t *testing.T) {

	_, session, _ := newSpooledReplicaSetSession(t)
	service := UserConnection{encryptionKey: testDomainCipher}

	userConnection := newSaveTestConnection(true)
	require.NoError(t, service.Save(session, &userConnection, "test"))

	// A READY connection with no audience is refused at the write, whoever asks
	stored := loadSaveTestConnection(t, &service, session, userConnection.UserConnectionID)
	stored.StateID = delta.NewString(model.UserConnectionStatePending)
	stored.StateID.Set(model.UserConnectionStateReady)

	require.Error(t, service.save(session, &stored, "test"))
	require.Equal(t, model.UserConnectionStatePending, loadSaveTestConnection(t, &service, session, userConnection.UserConnectionID).StateID.Value())
}
