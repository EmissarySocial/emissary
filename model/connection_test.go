package model

import (
	"testing"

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
