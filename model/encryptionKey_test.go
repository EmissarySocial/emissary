package model

import (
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
	require.NotPanics(t, func() { first.Vault.SetString(EncryptionKeyVaultEd25519PrivateKey, "value") })
	require.False(t, first.HasEd25519())
}

// TestEncryptionKey_HasEd25519 confirms that the key counts as present only when the public half
// and the sealed private half are both there
func TestEncryptionKey_HasEd25519(t *testing.T) {

	masterKey := make([]byte, 32)

	// sealed returns an EncryptionKey whose Vault holds an encrypted value under the given name
	sealed := func(name string) EncryptionKey {
		result := NewEncryptionKey()
		result.Vault.SetString(name, "private")
		require.NoError(t, result.Vault.Encrypt(masterKey))
		return result
	}

	t.Run("Neither", func(t *testing.T) {
		encryptionKey := NewEncryptionKey()
		require.False(t, encryptionKey.HasEd25519())
	})

	t.Run("ZeroValue", func(t *testing.T) {
		encryptionKey := EncryptionKey{}
		require.False(t, encryptionKey.HasEd25519())
	})

	t.Run("PublicOnly", func(t *testing.T) {
		encryptionKey := NewEncryptionKey()
		encryptionKey.Ed25519PublicKey = "public"
		require.False(t, encryptionKey.HasEd25519())
	})

	t.Run("PrivateOnly", func(t *testing.T) {
		encryptionKey := sealed(EncryptionKeyVaultEd25519PrivateKey)
		require.False(t, encryptionKey.HasEd25519())
	})

	t.Run("AnotherSealedValue", func(t *testing.T) {
		encryptionKey := sealed("somethingElse")
		encryptionKey.Ed25519PublicKey = "public"
		require.False(t, encryptionKey.HasEd25519())
	})

	t.Run("Both", func(t *testing.T) {
		encryptionKey := sealed(EncryptionKeyVaultEd25519PrivateKey)
		encryptionKey.Ed25519PublicKey = "public"
		require.True(t, encryptionKey.HasEd25519())
	})
}
