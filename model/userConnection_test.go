package model

import (
	"encoding/json"
	"testing"

	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
)

// TestUserConnection verifies that every UserConnection property round-trips through the schema
func TestUserConnection(t *testing.T) {

	userConnection := NewUserConnection()

	s := schema.New(UserConnectionSchema())

	table := []tableTestItem{
		{"userConnectionId", "123412341234123412341234", nil},
		{"userId", "123456781234567812345678", nil},
		{"type", UserConnectionTypeMailchimp, nil},
		{"isActive", true, nil},
		{"data." + UserConnectionDataCenter, "us6", nil},
		{"data." + UserConnectionDataAudienceID, "abc123", nil},
		{"vault." + UserConnectionVaultAPIKey, "a-secret-value", VaultObscuredValue},
	}

	tableTest_Schema(t, &s, &userConnection, table)
}

// TestUserConnection_StateIsReadOnly confirms no form can write a connection's state, which
// only the service decides
func TestUserConnection_StateIsReadOnly(t *testing.T) {

	userConnection := NewUserConnection()
	userConnection.StateMessage = "Mailchimp said no"
	s := schema.New(UserConnectionSchema())

	require.Error(t, s.Set(&userConnection, "stateId", UserConnectionStateReady))
	require.Error(t, s.Set(&userConnection, "stateMessage", ""))

	require.Equal(t, UserConnectionStatePending, userConnection.StateID.Value())
	require.Equal(t, "Mailchimp said no", userConnection.StateMessage)

	// Both still read, for the settings page and for validation
	stateID, err := s.Get(&userConnection, "stateId")
	require.NoError(t, err)
	require.Equal(t, UserConnectionStatePending, stateID)
}

// TestUserConnection_IsConnecting pins the predicate the settings page waits on
func TestUserConnection_IsConnecting(t *testing.T) {

	table := []struct {
		name     string
		isActive bool
		state    string
		message  string
		expected bool
	}{
		{"saved, no answer yet", true, UserConnectionStatePending, "", true},
		{"new key saved over a refused one", true, UserConnectionStateReconnect, "", true},
		{"answered: set up", true, UserConnectionStateReady, "", false},
		{"answered: unfinished", true, UserConnectionStatePending, "Add an Audience ID", false},
		{"answered: refused", true, UserConnectionStateReconnect, "Mailchimp said no", false},
		{"switched off", false, UserConnectionStatePending, "", false},
	}

	for _, test := range table {

		t.Run(test.name, func(t *testing.T) {

			userConnection := NewUserConnection()
			userConnection.IsActive.Set(test.isActive)
			userConnection.StateID.Set(test.state)
			userConnection.StateMessage = test.message

			require.Equal(t, test.expected, userConnection.IsConnecting())
		})
	}
}

// TestUserConnection_IsActiveTracksChanges pins the switch that drives connect and disconnect
func TestUserConnection_IsActiveTracksChanges(t *testing.T) {

	// The service keys on IsChanged() to decide whether to install or remove this connection
	// at the remote service. Writing the field directly instead of through the schema would
	// lose the change, and the connection would never be installed.
	userConnection := NewUserConnection()
	s := schema.New(UserConnectionSchema())

	require.False(t, userConnection.IsActive.IsChanged())

	require.NoError(t, s.Set(&userConnection, "isActive", true))

	require.True(t, userConnection.IsActive.IsChanged())
	require.True(t, userConnection.IsActive.IsTrue())
}

// TestUserConnection_SecretsDoNotExport confirms a connection's credential stays out of JSON
func TestUserConnection_SecretsDoNotExport(t *testing.T) {

	// Placement is the whole of the export policy: Vault carries `json:"-"` on every
	// persisted field, and Data does not, so a secret written to Data would ship.
	userConnection := NewUserConnection()
	userConnection.Vault.SetString(UserConnectionVaultAPIKey, "a-secret-value")
	userConnection.Vault.SetString(UserConnectionVaultWebhookSecret, "another-secret-value")
	userConnection.Data.SetString(UserConnectionDataCenter, "us6")

	exported, err := json.Marshal(userConnection)

	require.NoError(t, err)
	require.NotContains(t, string(exported), "a-secret-value")
	require.NotContains(t, string(exported), "another-secret-value")
}

// TestUserConnection_IsReady pins the single predicate that every sync hook consults
func TestUserConnection_IsReady(t *testing.T) {

	table := []struct {
		name     string
		isActive bool
		status   string
		expected bool
	}{
		{"switched on and set up", true, UserConnectionStateReady, true},
		{"switched on, setup unfinished", true, UserConnectionStatePending, false},
		{"switched on but rejected", true, UserConnectionStateReconnect, false},
		{"switched off", false, UserConnectionStateReady, false},
		{"switched off and rejected", false, UserConnectionStateReconnect, false},
	}

	// The second row is the one that changed with D39.  A connection whose API key works but
	// whose audience was never chosen is still PENDING, and used to pass this predicate --
	// so the inbound webhook trusted a connection that could not push or receive anything.

	for _, test := range table {

		t.Run(test.name, func(t *testing.T) {

			userConnection := NewUserConnection()
			userConnection.IsActive.Set(test.isActive)
			userConnection.StateID.Set(test.status)

			require.Equal(t, test.expected, userConnection.IsReady())
		})
	}
}

// TestUserConnection_SetupStates confirms the three states a connection moves through
func TestUserConnection_SetupStates(t *testing.T) {

	// NeedsSetup and IsConfigured and NeedsReconnect are mutually exclusive, and exactly one
	// of them is true at any time.  The settings row branches on all three.

	table := []struct {
		status         string
		needsSetup     bool
		isConfigured   bool
		needsReconnect bool
	}{
		{UserConnectionStatePending, true, false, false},
		{UserConnectionStateReady, false, true, false},
		{UserConnectionStateReconnect, false, false, true},

		// An empty status is NO state at all -- not even "needs setup" -- which is why upgrade
		// slot 31 rewrites every pre-D48 row to PENDING rather than leaving them to fall through.
		{"", false, false, false},
	}

	for _, test := range table {

		t.Run(test.status, func(t *testing.T) {

			userConnection := NewUserConnection()
			userConnection.StateID.Set(test.status)

			require.Equal(t, test.needsSetup, userConnection.NeedsSetup())
			require.Equal(t, test.isConfigured, userConnection.IsConfigured())
			require.Equal(t, test.needsReconnect, userConnection.NeedsReconnect())
		})
	}
}

// TestUserConnection_HasWebhook confirms the flag that D40 leaves behind when an install fails
func TestUserConnection_HasWebhook(t *testing.T) {

	// A webhook that would not install leaves an EMPTY webhookId rather than blocking the
	// connection, and this is the only trace of that -- read by the settings row and by the
	// disconnect path that has to know whether there is anything to remove.

	userConnection := NewUserConnection()
	require.False(t, userConnection.HasWebhook())

	userConnection.Data.SetString(UserConnectionDataWebhookID, "wh1")
	require.True(t, userConnection.HasWebhook())
}

// TestUserConnection_HasNoFieldsProjection guards the trap that would make a configured
// connection read as unconfigured
func TestUserConnection_HasNoFieldsProjection(t *testing.T) {

	// QueryBuilder projects with T.Fields(), and a projection omitting `vault` would hand
	// working code a connection with no credential in it. Having no projection at all is
	// what makes that impossible; MerchantAccount's projection omits exactly that field.
	var object any = NewUserConnection()

	_, hasFields := object.(interface{ Fields() []string })

	require.False(t, hasFields, "UserConnection must not define a Fields() projection")
}

// TestNewUserConnection_StartsPending pins the constructor's half of D48
func TestNewUserConnection_StartsPending(t *testing.T) {

	// Following does the same with NEW. Without this line a fresh record has no status and
	// matches none of the three predicates, so the settings row would render it as nothing.
	userConnection := NewUserConnection()

	require.Equal(t, UserConnectionStatePending, userConnection.StateID.Value())
	require.True(t, userConnection.NeedsSetup())
}

// TestUserConnection_EveryStatusValidates pins the schema's enum to the three named states
func TestUserConnection_EveryStatusValidates(t *testing.T) {

	// This is the regression D48 shipped: PENDING was added to the constants, the constructor,
	// and both assignment sites, but not to the schema's enum -- so every new connection was
	// refused by Save with "Must be one of the specified values" before it reached Mailchimp.
	// Nothing validated a whole record in any state but READY.

	s := schema.New(UserConnectionSchema())

	for _, status := range []string{UserConnectionStatePending, UserConnectionStateReady, UserConnectionStateReconnect} {

		t.Run(status, func(t *testing.T) {

			userConnection := NewUserConnection()
			userConnection.Type = UserConnectionTypeMailchimp
			userConnection.StateID.Set(status)

			err := s.Validate(&userConnection)
			require.NoError(t, err)
		})
	}

	// And the empty string is no longer a state, so the schema refuses it: a row that somehow
	// skipped upgrade slot 31 fails loudly here rather than rendering as nothing.
	t.Run("empty is not a state", func(t *testing.T) {

		userConnection := NewUserConnection()
		userConnection.Type = UserConnectionTypeMailchimp
		userConnection.StateID.Set("")

		err := s.Validate(&userConnection)
		require.Error(t, err)
	})
}
