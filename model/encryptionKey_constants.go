package model

// EncryptionKeyTypeUser identifies an EncryptionKey that is owned by a User/Actor
const EncryptionKeyTypeUser = "User"

// EncryptionKeyTypeStream identifies an EncryptionKey that is owned by a Stream/Actor
const EncryptionKeyTypeStream = "Stream"

// EncryptionKeyAlgorithmRSA marks the RSA key that signs an actor's HTTP requests
const EncryptionKeyAlgorithmRSA = "RSA"

// EncryptionKeyAlgorithmEd25519 marks the Ed25519 key that signs an actor's integrity proofs
const EncryptionKeyAlgorithmEd25519 = "Ed25519"

// EncryptionKeyEncodingPlaintext marks a key whose private half is still stored unencrypted,
// in `privatePEM`.  No key is created this way any more.
const EncryptionKeyEncodingPlaintext = "plaintext"

// EncryptionKeyEncodingVault marks a key whose private half is sealed in its Vault
const EncryptionKeyEncodingVault = "vault"

// EncryptionKeyVaultPrivateKey names the Vault value that holds a key's private half, as PEM
const EncryptionKeyVaultPrivateKey = "privateKey"
