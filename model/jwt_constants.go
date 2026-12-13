package model

// JWTKeyAlgorithmVault marks a key whose secret is sealed in its Vault with the domain's master key
const JWTKeyAlgorithmVault = "VAULT"

// JWTKeyAlgorithmPlaintext marks a legacy key in the common database, whose secret is plaintext hex
const JWTKeyAlgorithmPlaintext = "PLAINTEXT"

// JWTKeyNameAPI names a domain's permanent key, which signs only the tokens that never expire
const JWTKeyNameAPI = "APIKEY"

// JWTKeyVaultSecret names the Vault value that holds a key's secret, as hex
const JWTKeyVaultSecret = "key"
