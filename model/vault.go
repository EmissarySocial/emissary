package model

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"io"
	"maps"
	"slices"

	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
)

/******************************************
 * Vault
 *
 * Secure storage for secrets on any model object, sealed with the domain's
 * master key. Values are masked on read and the mask ignored on write, so a
 * settings form round-trips a secret without displaying or erasing it.
 * Cardinal rule: AES-GCM is counter mode. Reusing a (key, nonce) pair leaks
 * the XOR of the plaintexts sealed under it, so a stored nonce is an OUTPUT
 * of sealing and must never become an input.
 ******************************************/

// Written with help from https://pkg.go.dev/crypto/cipher#NewGCM

// Vault secures sensitive data in any model object
type Vault struct {
	Encrypted mapof.String `json:"-" bson:"encrypted"` // Encrypted vault data (generated from plaintext when saved)
	Nonces    mapof.String `json:"-" bson:"nonces"`    // Nonce used to encrypt each value, keyed the same as `Encrypted`
	Nonce     string       `json:"-" bson:"nonce"`     // DEPRECATED. Shared nonce written by an earlier format; still read, never written.
	plaintext mapof.String `json:"-" bson:"-"`         // Values set since the last Encrypt, which drops them once sealed
}

// NewVault returns a fully initialized Vault object
func NewVault() Vault {

	return Vault{
		Encrypted: mapof.String{},
		Nonces:    mapof.String{},
		plaintext: mapof.String{},
	}
}

// Clone returns a copy of this Vault that shares no map with the original
func (vault Vault) Clone() Vault {

	// maps.Clone keeps a nil map nil, so a decoded Vault clones as it was decoded
	result := vault
	result.Encrypted = maps.Clone(vault.Encrypted)
	result.Nonces = maps.Clone(vault.Nonces)
	result.plaintext = maps.Clone(vault.plaintext)

	// Send in the clones
	return result
}

// Sealed returns a copy of this Vault without its unsealed values, as the database stores it
func (vault Vault) Sealed() Vault {

	// Sharing the sealed maps is safe, because no Vault method writes into a map in place
	result := vault
	result.plaintext = nil
	return result
}

// HasString returns TRUE if the vault has a value for the specified name
func (vault Vault) HasString(name string) bool {

	// Lightweight: this checks for presence only, and never decrypts.
	if _, ok := vault.Encrypted[name]; ok {
		return true
	}

	if _, ok := vault.plaintext[name]; ok {
		return true
	}

	return false
}

// GetStringOK returns the human-visible value for the specified name: the mask
// when a value is present, or a blank string when it is not
func (vault Vault) GetStringOK(name string) (string, bool) {

	if _, ok := vault.Encrypted[name]; ok {
		return VaultObscuredValue, true
	}

	if _, ok := vault.plaintext[name]; ok {
		return VaultObscuredValue, true
	}

	return "", false
}

// SetString sets the value for a specified name in the vault
func (vault *Vault) SetString(name string, value string) bool {

	// RULE: Replace each map rather than write into it, because a struct copy of this Vault
	// shares its maps with the original, which may be the cached Domain's (see AGENTS.md)
	if value == "" {
		vault.plaintext = withoutKey(vault.plaintext, name)
		vault.Encrypted = withoutKey(vault.Encrypted, name)

		// The nonce is meaningless without the ciphertext it opened, so it goes too.
		// Leaving it behind would accumulate orphans that outlive every value they described.
		vault.Nonces = withoutKey(vault.Nonces, name)
		return true
	}

	// A `VaultObscuredValue` posted back from a form is the mask, not a new secret,
	// so it is ignored rather than written over the stored value.
	if isEncryptable(value) {
		vault.plaintext = withKey(vault.plaintext, name, value)
	}

	return true
}

// NeedsEncryption returns TRUE if this Vault holds a value that has been set but
// not yet sealed
func (vault Vault) NeedsEncryption() bool {

	// Callers ask this to decide whether to obtain an encryption key at all. Where a
	// key is missing or malformed, obtaining one is a failure rather than a cost.
	return vault.hasEncryptableValues()
}

// Encrypt seals this Vault's plaintext values using the provided key, then drops the plaintext
func (vault *Vault) Encrypt(encryptionKey []byte) error {

	const location = "model.Vault.Encrypt"

	if vault.Encrypted == nil {
		vault.Encrypted = mapof.NewString()
	}

	if vault.Nonces == nil {
		vault.Nonces = mapof.NewString()
	}

	// If there are no plaintext values, then there is nothing to encrypt, so drop the
	// (empty) plaintext and exit before setting up a block cipher.
	if !vault.hasEncryptableValues() {
		vault.plaintext = nil
		return nil
	}

	// Create AES block cipher
	block, err := aes.NewCipher(encryptionKey)

	if err != nil {
		return derp.Wrap(err, location, "Creating AES block cipher")
	}

	// Create GCM
	// UNREACHABLE ERROR: NewGCM fails only on a block size other than 16, and aes.NewCipher
	// never returns one. Checked anyway, because the alternative is trusting that forever.
	aesgcm, err := cipher.NewGCM(block)

	if err != nil {
		return derp.Wrap(err, location, "Generating GCM cipher")
	}

	// RULE: Seal into fresh maps, and assign them only once every value is sealed, so no shared
	// map is ever written and a failure leaves this Vault exactly as it was
	encrypted := vault.Encrypted.Clone()
	nonces := vault.Nonces.Clone()

	// Encrypt all plaintext values in the vault
	for property, value := range vault.plaintext {

		// DEFENSIVE: SetString already refuses empty and obscured values, so this cannot
		// fire today. It stays because a future second writer forgetting that rule would
		// seal a placeholder as if it were a secret.
		if !isEncryptable(value) {
			continue
		}

		// RULE: every value gets a FRESH nonce, every time it is sealed -- across values
		// and across versions of one value alike. Never read a stored nonce here; see the
		// cardinal rule at the top of this file.
		nonce, err := newNonce(aesgcm)

		if err != nil {
			return derp.Wrap(err, location, "Generating nonce", property)
		}

		ciphertext := aesgcm.Seal(nil, nonce, []byte(value), nil)

		encrypted[property] = hex.EncodeToString(ciphertext)
		nonces[property] = hex.EncodeToString(nonce)
	}

	// Publish the sealed maps, and drop the values just sealed.  Assign nil and never clear(),
	// because a struct copy of this Vault may share the plaintext map.
	vault.Encrypted = encrypted
	vault.Nonces = nonces
	vault.plaintext = nil

	return nil
}

// Decrypt opens the named values in this Vault using the provided key
func (vault Vault) Decrypt(encryptionKey []byte, values ...string) (mapof.String, error) {

	const location = "model.Vault.Decrypt"

	result := make(mapof.String, len(values))

	// If there are no encrypted values, then there is nothing to decrypt, so skip
	// cipher setup entirely.  This mirrors the early exit in Encrypt.
	if len(vault.Encrypted) == 0 {
		vault.patchPlaintext(result, values...)
		return result, nil
	}

	// Create AES block cipher
	block, err := aes.NewCipher(encryptionKey)

	if err != nil {
		return nil, derp.Wrap(err, location, "Creating AES block cipher")
	}

	// Create GCM
	// UNREACHABLE ERROR: see the matching note in Encrypt.
	aesgcm, err := cipher.NewGCM(block)

	if err != nil {
		return nil, derp.Wrap(err, location, "Generating GCM cipher")
	}

	// Decode ciphertext values
	for property, value := range vault.Encrypted {

		// If values are specified, then only decrypt those values.
		if len(values) > 0 {
			if !slices.Contains(values, property) {
				continue
			}
		}

		// Resolve the nonce for THIS value, falling back to the shared nonce written
		// by the earlier format for records that have not been re-saved since.
		nonce, err := vault.nonceFor(aesgcm, property)

		if err != nil {
			return nil, derp.Wrap(err, location, "Reading nonce for value in vault", property)
		}

		ciphertext, err := hex.DecodeString(value)

		if err != nil {
			return nil, derp.Wrap(err, location, "Invalid ciphertext in vault", property)
		}

		plaintext, err := aesgcm.Open(nil, nonce, ciphertext, nil)

		if err != nil {
			return nil, derp.Wrap(err, location, "Decrypting value in vault", property)
		}

		result[property] = string(plaintext)
	}

	// Patch plaintext values into the result
	vault.patchPlaintext(result, values...)

	// Success.
	return result, nil
}

// patchPlaintext copies the vault's not-yet-encrypted plaintext values into result,
// honoring the same optional property filter that Decrypt applies.
func (vault Vault) patchPlaintext(result mapof.String, values ...string) {

	// If a property is in the plaintext, then it hasn't been encrypted/saved yet.
	// It is still valid to use, so include it here, if applicable.
	for property, value := range vault.plaintext {

		// If values are specified, then only include those values.
		if len(values) > 0 {
			if !slices.Contains(values, property) {
				continue
			}
		}

		result[property] = value
	}
}

// hasEncryptableValue returns TRUE if there are any non-empty/non-obscured values in the vault
// that should be encrypted
func (vault Vault) hasEncryptableValues() bool {

	for _, value := range vault.plaintext {
		if isEncryptable(value) {
			return true
		}
	}

	return false
}

// nonceFor returns the nonce that opens the named value: the one stored beside it,
// or the shared nonce that an older record wrote for every value
func (vault Vault) nonceFor(aesgcm cipher.AEAD, property string) ([]byte, error) {

	const location = "model.Vault.nonceFor"

	// This never generates a nonce. Decryption is a read, and a missing nonce is a
	// fact about the stored record, not something to invent a substitute for.
	encoded, ok := vault.Nonces[property]

	// LEGACY: fall back to the single nonce that older records share across every value
	if !ok || encoded == "" {
		encoded = vault.Nonce
	}

	if encoded == "" {
		return nil, derp.Internal(location, "Vault has no nonce for this value", property)
	}

	nonce, err := hex.DecodeString(encoded)

	if err != nil {
		return nil, derp.Wrap(err, location, "Invalid nonce in vault", property)
	}

	// RULE: GCM PANICS on a nonce of the wrong size rather than returning an error, so a
	// truncated or corrupted value read from the database would crash the request that
	// touched it.  Check the length here, where it can be reported instead.
	if len(nonce) != aesgcm.NonceSize() {
		return nil, derp.Internal(location, "Nonce in vault is the wrong length", property, len(nonce), aesgcm.NonceSize())
	}

	return nonce, nil
}

// newNonce returns a fresh, cryptographically random nonce sized for the provided cipher
func newNonce(aesgcm cipher.AEAD) ([]byte, error) {

	const location = "model.vault.newNonce"

	nonce := make([]byte, aesgcm.NonceSize())

	// UNREACHABLE ERROR: crypto/rand.Reader failing is a process-level fault, not a
	// condition this package can recover from -- but a silently short nonce would be far
	// worse than an error, so it is checked.
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, derp.Wrap(err, location, "Generating nonce")
	}

	return nonce, nil
}

// isEncryptable returns true if the value is not empty and not a `VaultObscuredValue`
func isEncryptable(value string) bool {
	if value == "" {
		return false
	}

	if value == VaultObscuredValue {
		return false
	}

	return true
}

// withKey returns a copy of original that also holds name=value, leaving original unchanged
func withKey(original mapof.String, name string, value string) mapof.String {

	result := original.Clone()

	if result == nil {
		result = mapof.NewString()
	}

	result[name] = value
	return result
}

// withoutKey returns original without name, copying it only when name is present
func withoutKey(original mapof.String, name string) mapof.String {

	// An absent key needs no change, so the map is returned as it is, nil included
	if _, exists := original[name]; !exists {
		return original
	}

	result := original.Clone()
	delete(result, name)
	return result
}
