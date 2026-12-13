package model

import (
	"encoding/hex"
	"reflect"
	"sync"
	"testing"

	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestVault verifies that values written into a Vault survive an encrypt/decrypt round-trip
func TestVault(t *testing.T) {

	encryptionKey, _ := hex.DecodeString("6368616e676520746869732070617373776f726420746f206120736563726574")

	vault := NewVault()

	// Set Values
	vault.SetString("numbers", "1234567890")
	vault.SetString("letters", "ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	vault.SetString("symbols", "!@#$%^&*()")
	vault.SetString("empty", "")

	// Encrypt/Save Values
	err := vault.Encrypt(encryptionKey)
	require.Nil(t, err)

	// Retrieve Values
	numbers, ok := vault.GetStringOK("numbers")
	require.True(t, ok)
	require.Equal(t, VaultObscuredValue, numbers)

	letters, ok := vault.GetStringOK("letters")
	require.True(t, ok)
	require.Equal(t, VaultObscuredValue, letters)

	symbols, ok := vault.GetStringOK("symbols")
	require.True(t, ok)
	require.Equal(t, VaultObscuredValue, symbols)

	empty, ok := vault.GetStringOK("empty")
	require.False(t, ok)
	require.Equal(t, "", empty)

	missing, ok := vault.GetStringOK("missing")
	require.False(t, ok)
	require.Equal(t, "", missing)

	decrypted, err := vault.Decrypt(encryptionKey)
	require.Nil(t, err)

	require.Equal(t, "1234567890", decrypted["numbers"])
	require.Equal(t, "ABCDEFGHIJKLMNOPQRSTUVWXYZ", decrypted["letters"])
	require.Equal(t, "!@#$%^&*()", decrypted["symbols"])
}

// TestVault_DecryptEmpty proves that decrypting a vault with no encrypted values
// never touches the cipher, so it succeeds even with an unusable key (mirrors
// the early exit in Encrypt).
func TestVault_DecryptEmpty(t *testing.T) {

	vault := NewVault()

	// An empty vault decrypts successfully with a nil key
	decrypted, err := vault.Decrypt(nil)
	require.Nil(t, err)
	require.Empty(t, decrypted)

	// Not-yet-encrypted plaintext values are still returned
	vault.SetString("pending", "not-saved-yet")

	decrypted, err = vault.Decrypt(nil)
	require.Nil(t, err)
	require.Equal(t, "not-saved-yet", decrypted["pending"])

	// The property filter applies to plaintext values, too
	decrypted, err = vault.Decrypt(nil, "other")
	require.Nil(t, err)
	require.Empty(t, decrypted)
}

// TestVault_Encrypt_DropsPlaintext confirms that a sealed value is kept only as ciphertext,
// and that a failed seal keeps the plaintext so the caller can retry
func TestVault_Encrypt_DropsPlaintext(t *testing.T) {

	encryptionKey := testEncryptionKey(t)

	t.Run("Sealed", func(t *testing.T) {

		vault := NewVault()
		vault.SetString("key", "secret")
		require.NoError(t, vault.Encrypt(encryptionKey))

		require.Nil(t, vault.plaintext)
		require.False(t, vault.NeedsEncryption())
		require.True(t, vault.HasString("key"))

		decrypted, err := vault.Decrypt(encryptionKey, "key")
		require.NoError(t, err)
		require.Equal(t, "secret", decrypted["key"], "the value now comes from the ciphertext")
	})

	t.Run("CopyTakenBeforeSealing", func(t *testing.T) {

		// A struct copy shares the plaintext map, so the map is replaced, never cleared
		vault := NewVault()
		vault.SetString("key", "secret")
		published := vault

		require.NoError(t, vault.Encrypt(encryptionKey))
		require.Equal(t, "secret", published.plaintext["key"])
	})

	t.Run("NextWriteIsPrivate", func(t *testing.T) {

		vault := NewVault()
		vault.SetString("key", "secret")
		require.NoError(t, vault.Encrypt(encryptionKey))

		// A copy made after sealing shares no plaintext, so an edit to one never reaches the other
		published := vault
		vault.SetString("key", "edited")

		require.Nil(t, published.plaintext)
		require.True(t, vault.NeedsEncryption())
	})

	t.Run("FailedSealKeepsPlaintext", func(t *testing.T) {

		vault := NewVault()
		vault.SetString("key", "secret")
		require.Error(t, vault.Encrypt([]byte("too-short")))

		require.Equal(t, "secret", vault.plaintext["key"])
		require.Empty(t, vault.Encrypted)
		require.NoError(t, vault.Encrypt(encryptionKey))
		require.NotEmpty(t, vault.Encrypted["key"])
	})

	t.Run("NothingToSeal", func(t *testing.T) {

		vault := Vault{}
		require.NoError(t, vault.Encrypt(encryptionKey))
		require.Nil(t, vault.plaintext, "a vault with nothing to seal gains no plaintext map")
		require.Empty(t, vault.Encrypted)
	})
}

// TestVault_Clone confirms that a clone shares no map with its original, and keeps a nil map nil
func TestVault_Clone(t *testing.T) {

	encryptionKey := testEncryptionKey(t)

	t.Run("WritesStayInTheClone", func(t *testing.T) {

		original := NewVault()
		original.SetString("sealed", "sealed-secret")
		require.NoError(t, original.Encrypt(encryptionKey))
		original.SetString("pending", "pending-secret")
		original.Nonce = "legacy-nonce"

		clone := original.Clone()
		require.Equal(t, original, clone)

		// Write into every map a caller can reach through the clone
		clone.SetString("pending", "edited-secret")
		clone.SetString("added", "added-secret")
		clone.Encrypted["sealed"] = "edited-ciphertext"
		clone.Nonces["sealed"] = "edited-nonce"
		clone.SetString("sealed", "")

		require.Equal(t, mapof.String{"pending": "pending-secret"}, original.plaintext)
		require.Contains(t, original.Encrypted, "sealed")
		require.Contains(t, original.Nonces, "sealed")
		require.NotEqual(t, "edited-ciphertext", original.Encrypted["sealed"])
		require.Equal(t, "legacy-nonce", original.Nonce)

		decrypted, err := original.Decrypt(encryptionKey)
		require.NoError(t, err)
		require.Equal(t, mapof.String{"sealed": "sealed-secret", "pending": "pending-secret"}, decrypted)
	})

	t.Run("NilMapsStayNil", func(t *testing.T) {

		clone := Vault{}.Clone()
		require.Nil(t, clone.Encrypted)
		require.Nil(t, clone.Nonces)
		require.Nil(t, clone.plaintext)
	})

	t.Run("EmptyMapsStayEmpty", func(t *testing.T) {

		original := NewVault()
		clone := original.Clone()
		require.NotNil(t, clone.plaintext)

		clone.SetString("key", "secret")
		require.Empty(t, original.plaintext)
	})
}

// newPublishedVault returns a Vault as the cache holds one: one sealed value, plus the legacy nonce
func newPublishedVault(t *testing.T) Vault {

	t.Helper()

	vault := NewVault()
	vault.SetString("sealed", "sealed-secret")
	require.NoError(t, vault.Encrypt(testEncryptionKey(t)))
	vault.Nonce = "legacy-nonce"

	return vault
}

// TestVault_SetString_NeverWritesShared pins that a write through a struct copy never reaches the original
func TestVault_SetString_NeverWritesShared(t *testing.T) {

	original := newPublishedVault(t)
	original.SetString("pending", "pending-secret")
	snapshot := original.Clone()

	// A struct copy shares every map with the original
	duplicate := original
	duplicate.SetString("pending", "edited-secret")
	duplicate.SetString("added", "added-secret")
	duplicate.SetString("sealed", "")

	require.Equal(t, snapshot, original)
	require.Equal(t, mapof.String{"pending": "edited-secret", "added": "added-secret"}, duplicate.plaintext)
	require.NotContains(t, duplicate.Encrypted, "sealed")
	require.NotContains(t, duplicate.Nonces, "sealed")
}

// TestVault_Encrypt_NeverWritesShared pins that sealing through a struct copy never reaches the original
func TestVault_Encrypt_NeverWritesShared(t *testing.T) {

	encryptionKey := testEncryptionKey(t)
	original := newPublishedVault(t)
	snapshot := original.Clone()

	duplicate := original
	duplicate.SetString("added", "added-secret")
	require.NoError(t, duplicate.Encrypt(encryptionKey))

	require.Equal(t, snapshot, original)
	require.NotContains(t, original.Encrypted, "added")

	decrypted, err := duplicate.Decrypt(encryptionKey)
	require.NoError(t, err)
	require.Equal(t, mapof.String{"sealed": "sealed-secret", "added": "added-secret"}, decrypted)
}

// TestVault_Encrypt_FailureChangesNothing pins that a failed seal leaves every map as it was
func TestVault_Encrypt_FailureChangesNothing(t *testing.T) {

	vault := newPublishedVault(t)
	vault.SetString("pending", "pending-secret")
	snapshot := vault.Clone()

	// A key of the wrong length fails before any value is sealed.  A nonce failure, the
	// only failure inside the loop, needs crypto/rand to fail and cannot be caused here.
	require.Error(t, vault.Encrypt([]byte("too-short")))
	require.Equal(t, snapshot, vault)
}

// TestVault_Sealed pins that Sealed drops unsealed values and keeps everything the database stores
func TestVault_Sealed(t *testing.T) {

	encryptionKey := testEncryptionKey(t)

	t.Run("DropsPlaintext", func(t *testing.T) {

		original := newPublishedVault(t)
		original.SetString("pending", "pending-secret")

		sealed := original.Sealed()

		require.Nil(t, sealed.plaintext)
		require.False(t, sealed.NeedsEncryption())
		require.Equal(t, original.Encrypted, sealed.Encrypted)
		require.Equal(t, original.Nonces, sealed.Nonces)
		require.Equal(t, "legacy-nonce", sealed.Nonce)

		decrypted, err := sealed.Decrypt(encryptionKey)
		require.NoError(t, err)
		require.Equal(t, mapof.String{"sealed": "sealed-secret"}, decrypted)
	})

	t.Run("LeavesTheOriginal", func(t *testing.T) {

		original := newPublishedVault(t)
		original.SetString("pending", "pending-secret")

		_ = original.Sealed()
		require.Equal(t, mapof.String{"pending": "pending-secret"}, original.plaintext)
	})

	t.Run("ZeroValue", func(t *testing.T) {
		require.Equal(t, Vault{}, Vault{}.Sealed())
	})
}

// TestVault_Clone_SharesNoMemory walks every field of a clone, so a new field that Clone misses fails here
func TestVault_Clone_SharesNoMemory(t *testing.T) {

	original := newPublishedVault(t)
	original.SetString("pending", "pending-secret")
	requireEveryFieldSet(t, original)

	clone := original.Clone()

	require.Equal(t, original, clone)
	requireNoSharedMemory(t, original, clone)
}

// TestVault_StructCopy_Concurrent edits struct copies of one Vault while others decrypt it.
// It proves nothing without -race.
func TestVault_StructCopy_Concurrent(t *testing.T) {

	encryptionKey := testEncryptionKey(t)
	original := newPublishedVault(t)
	snapshot := original.Clone()

	failures := make(chan string, 100)
	var waitGroup sync.WaitGroup

	// Readers decrypt the shared Vault, as every request does
	for range 4 {
		waitGroup.Go(func() {
			for range 200 {
				decrypted, err := original.Decrypt(encryptionKey)
				if (err != nil) || (decrypted["sealed"] != "sealed-secret") {
					failures <- "a reader saw a changed vault"
					return
				}
			}
		})
	}

	// Editors change struct copies, as a request editing a cached Connection does
	for range 4 {
		waitGroup.Go(func() {
			for range 200 {
				duplicate := original
				duplicate.SetString("sealed", "edited-secret")
				duplicate.SetString("added", "added-secret")
				if err := duplicate.Encrypt(encryptionKey); err != nil {
					failures <- err.Error()
					return
				}
				duplicate.SetString("sealed", "")
			}
		})
	}

	waitGroup.Wait()
	close(failures)

	for failure := range failures {
		require.Fail(t, failure)
	}

	require.Equal(t, snapshot, original)
}

// TestWithKey pins that withKey returns a new map and never changes the one it was given
func TestWithKey(t *testing.T) {

	t.Run("Nil", func(t *testing.T) {
		require.Equal(t, mapof.String{"key": "value"}, withKey(nil, "key", "value"))
	})

	t.Run("AddsWithoutChangingTheOriginal", func(t *testing.T) {
		original := mapof.String{"first": "one"}
		result := withKey(original, "second", "two")

		require.Equal(t, mapof.String{"first": "one"}, original)
		require.Equal(t, mapof.String{"first": "one", "second": "two"}, result)
		requireNoSharedMemory(t, original, result)
	})

	t.Run("Replaces", func(t *testing.T) {
		original := mapof.String{"key": "old"}
		require.Equal(t, mapof.String{"key": "new"}, withKey(original, "key", "new"))
		require.Equal(t, "old", original["key"])
	})
}

// TestWithoutKey pins that withoutKey copies only when it removes, and never changes the one it was given
func TestWithoutKey(t *testing.T) {

	t.Run("NilStaysNil", func(t *testing.T) {
		require.Nil(t, withoutKey(nil, "key"))
	})

	t.Run("AbsentKeyReturnsTheOriginal", func(t *testing.T) {
		original := mapof.String{"first": "one"}
		result := withoutKey(original, "missing")

		require.Equal(t, original, result)
		require.True(t, isSameMap(original, result), "an absent key needs no copy")
	})

	t.Run("RemovesWithoutChangingTheOriginal", func(t *testing.T) {
		original := mapof.String{"first": "one", "second": "two"}
		result := withoutKey(original, "second")

		require.Equal(t, mapof.String{"first": "one", "second": "two"}, original)
		require.Equal(t, mapof.String{"first": "one"}, result)
		requireNoSharedMemory(t, original, result)
	})

	t.Run("LastKeyLeavesAnEmptyMap", func(t *testing.T) {
		result := withoutKey(mapof.String{"key": "value"}, "key")
		require.NotNil(t, result)
		require.Empty(t, result)
	})
}

// isSameMap returns TRUE if both values are the same map in memory
func isSameMap(first mapof.String, second mapof.String) bool {
	_, isShared := sharedMemory(reflect.ValueOf(first), reflect.ValueOf(second), "value")
	return isShared
}
