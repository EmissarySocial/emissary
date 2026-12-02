package model

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestNewEncryptionKey confirms that a new EncryptionKey has an ID of its own and a Vault that
// is ready to hold a sealed value
func TestNewEncryptionKey(t *testing.T) {

	first := NewEncryptionKey()
	second := NewEncryptionKey()

	require.False(t, first.EncryptionKeyID.IsZero())
	require.NotEqual(t, first.EncryptionKeyID, second.EncryptionKeyID)
	require.Equal(t, first.EncryptionKeyID.Hex(), first.ID())

	// The Vault takes a value without a nil-map panic
	require.NotPanics(t, func() { first.Vault.SetString(EncryptionKeyVaultPrivateKey, "value") })
}

// TestEncryptionKey_IsSealed confirms that only a row marked for the vault reads its private key from there
func TestEncryptionKey_IsSealed(t *testing.T) {

	encryptionKey := NewEncryptionKey()
	require.False(t, encryptionKey.IsSealed(), "a row that names no encoding is not sealed")

	encryptionKey.Encoding = EncryptionKeyEncodingPlaintext
	require.False(t, encryptionKey.IsSealed())

	encryptionKey.Encoding = EncryptionKeyEncodingVault
	require.True(t, encryptionKey.IsSealed())
}

// TestEncryptionKey_VaultStaysOutOfJSON confirms that a sealed key's Vault is never marshalled
func TestEncryptionKey_VaultStaysOutOfJSON(t *testing.T) {

	encryptionKey := NewEncryptionKey()
	encryptionKey.Encoding = EncryptionKeyEncodingVault
	encryptionKey.Vault.SetString(EncryptionKeyVaultPrivateKey, "secret-value")

	data, err := json.Marshal(encryptionKey)
	require.NoError(t, err)
	require.NotContains(t, string(data), "secret-value")
	require.NotContains(t, string(data), "encrypted")
	require.NotContains(t, string(data), "nonces")
}
