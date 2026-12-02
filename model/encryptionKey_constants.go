package model

// EncryptionKeyTypeUser identifies an EncryptionKey that is owned by a User/Actor
const EncryptionKeyTypeUser = "User"

// EncryptionKeyTypeStream identifies an EncryptionKey that is owned by a Stream/Actor
const EncryptionKeyTypeStream = "Stream"

// EncryptionKeyVaultEd25519PrivateKey names the Vault value that holds the Ed25519 private key (PKCS #8 PEM)
const EncryptionKeyVaultEd25519PrivateKey = "ed25519PrivateKey"
