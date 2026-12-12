package model

import (
	"testing"
	"time"

	"github.com/benpate/data/journal"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// TestConnection verifies that every Connection property round-trips through the schema
func TestConnection(t *testing.T) {

	origin := NewConnection()

	s := schema.New(ConnectionSchema())

	table := []tableTestItem{
		{"connectionId", "123456781234567812345678", nil},
		{"providerId", "GIPHY", nil},
		{"type", "USER-PAYMENT", nil},
		{"data.random", "Any Value", nil},
		{"data.liveMode", "true", nil},
		// vault values are obscured on read-back by design, so a set secret reads as the mask.
		{"vault.apiKey", "secret-value", VaultObscuredValue},
		{"active", "true", true},
	}

	tableTest_Schema(t, &s, &origin, table)
}

// TestConnection_Copy_NoToken verifies that a Connection without an OAuth Token copies without one
func TestConnection_Copy_NoToken(t *testing.T) {

	connection := NewConnection()
	connection.ProviderID = "GIPHY"

	target := NewConnection()
	target.Token = &oauth2.Token{AccessToken: "stale"}

	require.NoError(t, connection.Copy(&target))
	require.Nil(t, target.Token)
	require.Equal(t, "GIPHY", target.ProviderID)
}

// TestConnection_Copy_Journal verifies that a copy keeps the original's create and update dates
func TestConnection_Copy_Journal(t *testing.T) {

	connection := NewConnection()
	connection.CreateDate = 1000
	connection.UpdateDate = 2000

	result, err := connection.Clone()
	require.NoError(t, err)

	require.Equal(t, int64(1000), result.CreateDate)
	require.Equal(t, int64(2000), result.UpdateDate)
}

// TestConnection_Copy_Token verifies that a copied Token is a separate value from the original
func TestConnection_Copy_Token(t *testing.T) {

	connection := NewConnection()
	connection.Token = &oauth2.Token{AccessToken: "original"}
	connection.Data["key"] = "original"

	result, err := connection.Clone()
	require.NoError(t, err)

	result.Token.AccessToken = "changed"
	result.Data["key"] = "changed"

	require.Equal(t, "original", connection.Token.AccessToken)
	require.Equal(t, "original", connection.Data["key"])
}

// TestConnection_Copy_SharesNoMemory walks every field of a copy, so a new field that Copy misses fails here
func TestConnection_Copy_SharesNoMemory(t *testing.T) {

	vault := newPublishedVault(t)
	vault.SetString("pending", "pending-secret")

	original := Connection{
		ConnectionID: NewConnection().ConnectionID,
		ProviderID:   "GIPHY",
		Type:         "IMAGE",
		Data:         mapof.Any{"key": "value", "nested": mapof.Any{"inner": "value"}, "list": []any{"one", "two"}},
		Vault:        vault,
		Token:        &oauth2.Token{AccessToken: "access", RefreshToken: "refresh", Expiry: time.Now()},
		Active:       true,
		Journal:      journal.Journal{CreateDate: 1000, UpdateDate: 2000, Note: "note", Revision: 3},
	}
	requireEveryFieldSet(t, original)

	t.Run("Copy", func(t *testing.T) {

		// A target full of other values proves that Copy replaces every field
		target := NewConnection()
		target.Token = &oauth2.Token{AccessToken: "stale"}
		target.Data["stale"] = "stale"

		require.NoError(t, original.Copy(&target))
		require.Equal(t, original, target)
		requireNoSharedMemory(t, original, target)
	})

	t.Run("Clone", func(t *testing.T) {

		clone, err := original.Clone()
		require.NoError(t, err)
		require.Equal(t, original, clone)
		requireNoSharedMemory(t, original, clone)
	})
}
