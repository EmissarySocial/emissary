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

// TestEncryptionKey_PrivateKeyStaysOutOfJSON confirms that neither form of the private half,
// the plaintext copy or the sealed one, is ever marshalled
func TestEncryptionKey_PrivateKeyStaysOutOfJSON(t *testing.T) {

	encryptionKey := NewEncryptionKey()
	encryptionKey.PublicPEM = "public-value"
	encryptionKey.PrivatePEM = "plaintext-secret"
	encryptionKey.Vault.SetString(EncryptionKeyVaultPrivateKey, "sealed-secret")
	require.NoError(t, encryptionKey.Vault.Encrypt(make([]byte, 32)))

	// The sealed form is really there, so its absence below means something
	ciphertext := encryptionKey.Vault.Encrypted.GetString(EncryptionKeyVaultPrivateKey)
	require.NotEmpty(t, ciphertext)

	data, err := json.Marshal(encryptionKey)
	require.NoError(t, err)

	text := string(data)
	require.Contains(t, text, "public-value")
	require.NotContains(t, text, "plaintext-secret")
	require.NotContains(t, text, "privatePEM")
	require.NotContains(t, text, "sealed-secret")
	require.NotContains(t, text, ciphertext)
	require.NotContains(t, text, "vault")
}
