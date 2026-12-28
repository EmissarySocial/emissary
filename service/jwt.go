package service

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/random"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/convert"
	"github.com/benpate/steranko"
	"github.com/golang-jwt/jwt/v5"
	"github.com/puzpuzpuz/xsync/v4"
)

// JWTUpgradeTaskName names the startup task that copies a domain's legacy keys into its own database
const JWTUpgradeTaskName = "JWT-Upgrade"

// JWTPurgeTaskName names the daily task that deletes a domain's expired keys
const JWTPurgeTaskName = "PurgeJWTKeys"

// jwtKeyDateFormat names each day's signing key
const jwtKeyDateFormat = "20060102"

// jwtKeyRetention is how long a daily key verifies tokens: steranko's 30-day cookie, plus the day the key signs
const jwtKeyRetention = 31 * 24 * time.Hour

// jwtKeyBytes is the length of every new secret
const jwtKeyBytes = 128

// jwtCacheCapacity is how many keys one domain keeps in memory before it starts over
const jwtCacheCapacity = 128

// JWT is one domain's service that signs and verifies JSON Web Tokens.  Every token
// it signs names this domain, and it accepts no token that names another.
type JWT struct {
	getDatabase       func() data.Server               // this domain's own database, which holds its keys.  Read LIVE, because a reload can reconnect it.
	getCommonDatabase func() data.Server               // the common database, read only for the plaintext keys made before keys moved to each domain
	getMasterKey      func() string                    // this domain's master key, which seals every key.  Read LIVE, because a reload can change it.
	cache             *xsync.Map[string, jwtCachedKey] // keys already opened; a stored key never changes
	issuer            string                           // this domain's hostname, written into every token as "iss"
	audience          string                           // this domain's DomainID, written into every token as "aud"
}

// jwtCachedKey is one opened key, kept in memory with the date that decides when it expires
type jwtCachedKey struct {
	secret  []byte // shared by every caller, so nothing may write into it
	keyDate int64  // Unix epoch (milliseconds) when the secret was made
}

// NewJWT returns the JWT service for one domain, which keeps its keys in getDatabase, sealed with getMasterKey
func NewJWT(getDatabase func() data.Server, getCommonDatabase func() data.Server, getMasterKey func() string, hostname string, domainID string) JWT {
	return JWT{
		getDatabase:       getDatabase,
		getCommonDatabase: getCommonDatabase,
		getMasterKey:      getMasterKey,
		cache:             xsync.NewMap[string, jwtCachedKey](),
		issuer:            jwtIssuer(hostname),
		audience:          domainID,
	}
}

// jwtIssuer normalizes a hostname the way the server's domain registry keys it
func jwtIssuer(hostname string) string {
	hostname, _, _ = strings.Cut(hostname, ":")
	hostname = strings.ToLower(hostname)
	return strings.TrimPrefix(hostname, "www.")
}

/******************************************
 * Domain Methods
 ******************************************/

// Stamp writes this domain's hostname ("iss") and DomainID ("aud") into a token's claims.
// It accepts jwt.MapClaims and *model.Authorization, and refuses any other type.
func (service *JWT) Stamp(claims jwt.Claims) error {

	const location = "service.JWT.Stamp"

	if err := service.validate(); err != nil {
		return derp.Wrap(err, location, "Validating JWT service")
	}

	switch typed := claims.(type) {

	case jwt.MapClaims:

		// RULE: Writing into a nil map panics
		if typed == nil {
			return derp.Internal(location, "Claims map is nil")
		}

		typed["iss"] = service.issuer
		typed["aud"] = service.audience

	case *model.Authorization:

		// RULE: Writing through a nil pointer panics
		if typed == nil {
			return derp.Internal(location, "Authorization is nil")
		}

		typed.Issuer = service.issuer
		typed.Audience = jwt.ClaimStrings{service.audience}

	default:
		return derp.Internal(location, "Claims of this type cannot name a domain")
	}

	// Signed, sealed, delivered
	return nil
}

// checkDomain refuses claims that do not name this domain as both their issuer and their audience
func (service *JWT) checkDomain(claims jwt.Claims) error {

	const location = "service.JWT.checkDomain"

	// RULE: A token must carry claims
	if claims == nil {
		return derp.Unauthorized(location, "Token has no claims")
	}

	// RULE: The token's issuer must be this domain's hostname (BUG-305)
	issuer, err := claims.GetIssuer()

	if err != nil {
		return derp.Unauthorized(location, "Token issuer cannot be read")
	}

	if issuer != service.issuer {
		return derp.Unauthorized(location, "Token was not issued by this domain", service.issuer)
	}

	// RULE: The token's only audience must be this domain's DomainID (BUG-305)
	audience, err := claims.GetAudience()

	if err != nil {
		return derp.Unauthorized(location, "Token audience cannot be read")
	}

	if (len(audience) != 1) || (audience[0] != service.audience) {
		return derp.Unauthorized(location, "Token was not issued for this domain", service.issuer)
	}

	// You shall pass
	return nil
}

// validate returns an error unless this service can name its domain and reach its keys
func (service *JWT) validate() error {

	const location = "service.JWT.validate"

	if service == nil {
		return derp.Internal(location, "JWT service is nil")
	}

	// RULE: Every token names its domain, so a service that cannot name one signs and verifies nothing
	if service.issuer == "" {
		return derp.Internal(location, "Domain has no hostname")
	}

	if service.audience == "" {
		return derp.Internal(location, "Domain has no DomainID in its configuration", service.issuer)
	}

	if service.getDatabase == nil {
		return derp.Internal(location, "JWT service has no database", service.issuer)
	}

	if service.getMasterKey == nil {
		return derp.Internal(location, "JWT service has no master key", service.issuer)
	}

	return nil
}

/******************************************
 * steranko.KeyService Methods
 ******************************************/

// GetCurrentKey returns the name and value of today's signing key, creating it if necessary.
// This method is a part of the steranko.KeyService interface.
func (service *JWT) GetCurrentKey() (string, any, error) {

	const location = "service.JWT.GetCurrentKey"

	// New keys are generated for each day
	keyName := time.Now().Format(jwtKeyDateFormat)
	secret, err := service.loadOrCreate(keyName)

	if err != nil {
		return "", nil, derp.Wrap(err, location, "Loading today's JWT key", keyName)
	}

	return keyName, secret, nil
}

// GetAPIKey returns the name and value of this domain's permanent key, creating it if necessary.
// It signs only the tokens that never expire, because the daily purge never deletes it.
func (service *JWT) GetAPIKey() (string, any, error) {

	const location = "service.JWT.GetAPIKey"

	secret, err := service.loadOrCreate(model.JWTKeyNameAPI)

	if err != nil {
		return "", nil, derp.Wrap(err, location, "Loading the permanent JWT key")
	}

	return model.JWTKeyNameAPI, secret, nil
}

// FindKey returns the key that verifies a token, once the token proves that it names this domain.
// This method is a part of the steranko.KeyService interface.
func (service *JWT) FindKey(token *jwt.Token) (any, error) {

	const location = "service.JWT.FindKey"

	if err := service.validate(); err != nil {
		return nil, derp.Wrap(err, location, "Validating JWT service")
	}

	// RULE: Token must exist
	if token == nil {
		return nil, derp.Unauthorized(location, "Token is missing")
	}

	// RULE: Check the domain before anything else.  golang-jwt decodes the claims before it calls
	// FindKey and checks the signature after, so a forged domain still fails the signature (BUG-305)
	if err := service.checkDomain(token.Claims); err != nil {
		return nil, derp.Wrap(err, location, "Checking the token's domain")
	}

	// Load the key from the cache/database
	keyName := convert.String(token.Header["kid"])
	secret, err := service.load(keyName)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading JWT Key", keyName)
	}

	// Return the key plaintext
	return secret, nil
}

// Parse retrieves a JWT token from the request, and parses it into a JWT token.
// This method is a part of the steranko.KeyService interface.
func (service *JWT) Parse(request *http.Request) (*jwt.Token, error) {
	authorization := request.Header.Get("Authorization")
	authorization = strings.TrimPrefix(authorization, "Bearer ")
	return service.ParseString(authorization)
}

// ParseString parses and verifies a JWT from its encoded string form
func (service *JWT) ParseString(tokenString string) (*jwt.Token, error) {

	const location = "service.JWT.ParseString"

	// RULE: JWT token must not be empty
	if tokenString == "" {
		return nil, derp.BadRequest(location, "JWT token cannot be empty")
	}

	// Try to parse the JWT token
	claims := model.NewAuthorization()
	result, err := jwt.ParseWithClaims(tokenString, &claims, service.FindKey, steranko.JWTValidMethods())

	// The token is a live credential, so the error never carries it (BUG-173)
	if err != nil {
		return nil, derp.Wrap(err, location, "Parsing JSON Web Token")
	}

	// Success.
	return result, nil
}

/******************************************
 * Token Methods
 ******************************************/

// NewToken names this domain in the provided claims, and signs them into an encoded JWT
func (service *JWT) NewToken(claims jwt.Claims) (string, error) {

	const location = "service.JWT.NewToken"

	// Every token names the domain that signed it (BUG-305)
	if err := service.Stamp(claims); err != nil {
		return "", derp.Wrap(err, location, "Naming this domain in the token")
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS512, claims)

	// Get the signing key from the KeyService
	keyID, key, err := service.GetCurrentKey()

	if err != nil {
		return "", derp.Wrap(err, location, "Retrieving JWT key")
	}

	token.Header["kid"] = keyID

	// Try to generate encoded token
	result, err := token.SignedString(key)

	if err != nil {
		return "", derp.Wrap(err, location, "Signing JWT token")
	}

	// Return the encoded JWT
	return result, nil
}

// ParseToken parses and verifies a JWT, unmarshalling it into the provided claims
func (service *JWT) ParseToken(tokenString string, claims jwt.Claims) error {

	const location = "service.JWT.ParseToken"

	// Try to parse the JWT token using this key service.  The error never carries the token (BUG-173)
	if _, err := jwt.ParseWithClaims(tokenString, claims, service.FindKey, jwt.WithValidMethods([]string{"HS512"})); err != nil {
		return TokenParseError(err, location)
	}

	// You're so beautiful.
	return nil
}

// TokenParseError returns a server error when a token's key could not be loaded for a server reason,
// and an Unauthorized error for every other failure to parse a token
func TokenParseError(err error, location string) error {

	// RULE: No failure, no error
	if err == nil {
		return nil
	}

	// RULE: A key lookup that failed without the token's help is a server fault, reported as one (BUG-006216)
	if errors.Is(err, jwt.ErrTokenUnverifiable) && !derp.IsClientError(err) {
		return derp.Wrap(err, location, "Loading the token's key")
	}

	// Anything else is an expired, altered, or malformed token, or a key the token cannot use
	return derp.Wrap(err, location, "Invalid token", derp.WithUnauthorized())
}

/******************************************
 * Maintenance Methods
 ******************************************/

// CopyLegacyKeys seals into this domain's database every unexpired key in the common database that
// it does not hold yet, and returns how many it copied.  A key that cannot be copied is reported and skipped.
func (service *JWT) CopyLegacyKeys(ctx context.Context) (int, error) {

	const location = "service.JWT.CopyLegacyKeys"

	if err := service.validate(); err != nil {
		return 0, derp.Wrap(err, location, "Validating JWT service")
	}

	// RULE: A service without the common database has no legacy keys
	if service.getCommonDatabase == nil {
		return 0, nil
	}

	collection, err := service.collection(ctx, service.getCommonDatabase)

	if err != nil {
		return 0, derp.Wrap(err, location, "Connecting to legacy JWT collection")
	}

	// An expired key would be refused anyway, so only the keys inside retention are copied
	iterator, err := collection.Iterator(exp.GreaterOrEqual("createDate", jwtKeyCutoff()))

	if err != nil {
		return 0, derp.Wrap(err, location, "Listing legacy JWT keys")
	}

	defer derp.ReportFunc(iterator.Close)

	count := 0

	for record := model.NewJWTKey(); iterator.Next(&record); record = model.NewJWTKey() {

		// RULE: A run that is out of time stops, and says so, so that the task is run again
		if err := ctx.Err(); err != nil {
			return count, derp.Wrap(err, location, "Stopping before every key was copied")
		}

		copied, err := service.copyLegacyKey(&record)

		if err != nil {
			derp.Report(derp.Wrap(err, location, "Copying legacy JWT key", record.KeyName))
			continue
		}

		if copied {
			count++
		}
	}

	// A cursor that failed ends the loop just as an empty one does
	if err := iterator.Error(); err != nil {
		return count, derp.Wrap(err, location, "Reading legacy JWT keys")
	}

	return count, nil
}

// copyLegacyKey seals one legacy key into this domain's database, and returns TRUE unless the domain already held it
func (service *JWT) copyLegacyKey(record *model.JWTKey) (bool, error) {

	const location = "service.JWT.copyLegacyKey"

	// Skip a key that this domain already holds
	_, err := service.load(record.KeyName)

	if err == nil {
		return false, nil
	}

	if !derp.IsNotFound(err) {
		return false, derp.Wrap(err, location, "Loading JWT key", record.KeyName)
	}

	secret, keyDate, err := legacyJWTSecret(record)

	if err != nil {
		return false, derp.Wrap(err, location, "Reading legacy JWT key", record.KeyName)
	}

	if _, err := service.store(record.KeyName, secret, keyDate); err != nil {
		return false, derp.Wrap(err, location, "Storing JWT key", record.KeyName)
	}

	return true, nil
}

// PurgeExpiredKeys deletes every daily key that is too old to verify a token.  The permanent key stays.
func (service *JWT) PurgeExpiredKeys(ctx context.Context) error {

	const location = "service.JWT.PurgeExpiredKeys"

	if err := service.validate(); err != nil {
		return derp.Wrap(err, location, "Validating JWT service")
	}

	collection, err := service.collection(ctx, service.getDatabase)

	if err != nil {
		return derp.Wrap(err, location, "Connecting to JWT collection")
	}

	criteria := exp.LessThan("keyDate", jwtKeyCutoff()).AndNotEqual("keyName", model.JWTKeyNameAPI)

	if err := collection.HardDelete(criteria); err != nil {
		return derp.Wrap(err, location, "Deleting expired JWT keys", service.issuer)
	}

	// Out with the old
	return nil
}

/******************************************
 * Key Storage Methods
 ******************************************/

// loadOrCreate returns the named key, creating it if it is not stored
func (service *JWT) loadOrCreate(keyName string) ([]byte, error) {

	const location = "service.JWT.loadOrCreate"

	if err := service.validate(); err != nil {
		return nil, derp.Wrap(err, location, "Validating JWT service")
	}

	// If the key exists in the cache or database, then return it
	secret, err := service.load(keyName)

	if err == nil {
		return secret, nil
	}

	// RULE: Only a missing key is created.  Any other failure is returned, so a lost
	// connection never creates a second key under a name that already has one (BUG-305)
	if !derp.IsNotFound(err) {
		return nil, derp.Wrap(err, location, "Loading JWT key", keyName)
	}

	// The key does not exist yet, so make it
	secret, err = service.create(keyName)

	if err != nil {
		return nil, derp.Wrap(err, location, "Creating JWT key", keyName)
	}

	return secret, nil
}

// load retrieves a key from the cache or the domain's database, and opens it.
// A key that is not stored returns a NotFound error, and an expired key returns Unauthorized.
func (service *JWT) load(keyName string) ([]byte, error) {

	const location = "service.JWT.load"

	// If the key is in the cache, then return it
	if cached, exists := service.cache.Load(keyName); exists {

		// RULE: An expired key verifies nothing, even from the cache
		if isExpiredJWTKey(keyName, cached.keyDate) {
			return nil, derp.Unauthorized(location, "JWT key has expired", keyName)
		}

		return cached.secret, nil
	}

	// Create a request context that times out after 30 seconds
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)

	defer cancel()

	// Try to load the key from the database
	collection, err := service.collection(ctx, service.getDatabase)

	if err != nil {
		return nil, derp.Wrap(err, location, "Connecting to JWT collection")
	}

	record := model.NewJWTKey()

	if err := collection.Load(exp.Equal("keyName", keyName), &record); err != nil {
		return nil, derp.Wrap(err, location, "Loading JWT key", keyName)
	}

	// RULE: An expired key verifies nothing, even before the daily purge deletes it
	if isExpiredJWTKey(keyName, record.KeyDate) {
		return nil, derp.Unauthorized(location, "JWT key has expired", keyName)
	}

	// Open the sealed key into a usable secret
	secret, err := service.open(&record)

	if err != nil {
		return nil, derp.Wrap(err, location, "Opening JWT key", keyName)
	}

	// Save the secret in the memory cache
	service.cacheKey(keyName, secret, record.KeyDate)

	// Return the secret to the rest of the application
	return secret, nil
}

// create stores a new key, and returns whichever key the database holds under its name
func (service *JWT) create(keyName string) ([]byte, error) {

	const location = "service.JWT.create"

	// Adopt a legacy key with this name, so the tokens it signed before keys moved to each domain still verify
	secret, keyDate, err := service.loadLegacy(keyName)

	if err == nil {
		return service.store(keyName, secret, keyDate)
	}

	// RULE: Only a missing legacy key means a new secret.  Making one beside a legacy key would strand its tokens.
	if !derp.IsNotFound(err) {
		return nil, derp.Wrap(err, location, "Loading legacy JWT key", keyName)
	}

	// Generate a new secret
	secret, err = random.GenerateBytes(jwtKeyBytes)

	if err != nil {
		return nil, derp.Wrap(err, location, "Generating random bytes")
	}

	return service.store(keyName, secret, time.Now().UnixMilli())
}

// loadLegacy returns a plaintext key from the common database, and the date it was made
func (service *JWT) loadLegacy(keyName string) ([]byte, int64, error) {

	const location = "service.JWT.loadLegacy"

	// RULE: A service without the common database has no legacy keys
	if service.getCommonDatabase == nil {
		return nil, 0, derp.NotFound(location, "No legacy JWT keys", keyName)
	}

	// Create a request context that times out after 30 seconds
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)

	defer cancel()

	collection, err := service.collection(ctx, service.getCommonDatabase)

	if err != nil {
		return nil, 0, derp.Wrap(err, location, "Connecting to legacy JWT collection")
	}

	record := model.NewJWTKey()

	if err := collection.Load(exp.Equal("keyName", keyName), &record); err != nil {
		return nil, 0, derp.Wrap(err, location, "Loading legacy JWT key", keyName)
	}

	return legacyJWTSecret(&record)
}

// store seals a secret into this domain's database, and returns whichever key the database holds under its name
func (service *JWT) store(keyName string, secret []byte, keyDate int64) ([]byte, error) {

	const location = "service.JWT.store"

	record := model.NewJWTKey()
	record.KeyName = keyName
	record.KeyDate = keyDate

	if err := service.seal(&record, secret); err != nil {
		return nil, derp.Wrap(err, location, "Sealing JWT key", keyName)
	}

	// Create a request context that times out after 30 seconds
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)

	defer cancel()

	// Save the key to the database
	collection, err := service.collection(ctx, service.getDatabase)

	if err != nil {
		return nil, derp.Wrap(err, location, "Connecting to JWT collection")
	}

	if err := collection.Save(&record, "New key created"); err != nil {

		// The unique index refused this key because another server stored one first,
		// so everyone signs with the stored key instead (BUG-305)
		if derp.IsConflict(err) {
			return service.load(keyName)
		}

		return nil, derp.Wrap(err, location, "Saving JWT key", keyName)
	}

	// RULE: Cache a key only once it is stored, or this server signs with a key nobody else can find
	service.cacheKey(keyName, secret, keyDate)

	// Return the secret to the caller
	return secret, nil
}

// seal puts a secret into a key's Vault with this domain's master key, and proves that it opens again
func (service *JWT) seal(record *model.JWTKey, secret []byte) error {

	const location = "service.JWT.seal"

	// RULE: No usable master key means no key at all.  There is no plaintext fallback.
	masterKey, err := service.masterKey()

	if err != nil {
		return derp.Wrap(err, location, "Reading master key")
	}

	record.Vault.SetString(model.JWTKeyVaultSecret, hex.EncodeToString(secret))

	if err := record.Vault.Encrypt(masterKey); err != nil {
		return derp.Wrap(err, location, "Encrypting JWT key", record.KeyName)
	}

	record.Algorithm = model.JWTKeyAlgorithmVault

	// RULE: A key is stored only once its sealed copy is known to open to the same secret
	opened, err := service.open(record)

	if err != nil {
		return derp.Wrap(err, location, "Opening the sealed JWT key", record.KeyName)
	}

	if !bytes.Equal(opened, secret) {
		return derp.Internal(location, "Sealed JWT key does not match the original", record.KeyName)
	}

	// Under lock and key
	return nil
}

// open returns the secret sealed in a key's Vault
func (service *JWT) open(record *model.JWTKey) ([]byte, error) {

	const location = "service.JWT.open"

	// RULE: A key outside its Vault is never used, so plaintext cannot return to a domain's database
	if !record.IsSealed() {
		return nil, derp.Internal(location, "JWT key is not sealed", record.KeyName)
	}

	masterKey, err := service.masterKey()

	if err != nil {
		return nil, derp.Wrap(err, location, "Reading master key")
	}

	// RULE: Read only through Decrypt.  The Vault's getters return a mask, which decodes as nothing.
	values, err := record.Vault.Decrypt(masterKey, model.JWTKeyVaultSecret)

	if err != nil {
		return nil, derp.Wrap(err, location, "Decrypting JWT key", record.KeyName)
	}

	// RULE: Decrypt does not fail on a missing value, so check for one
	encoded := values[model.JWTKeyVaultSecret]

	if encoded == "" {
		return nil, derp.Internal(location, "JWT key has no secret in its Vault", record.KeyName)
	}

	secret, err := hex.DecodeString(encoded)

	if err != nil {
		return nil, derp.Wrap(err, location, "Decoding JWT key", record.KeyName)
	}

	// Open sesame
	return secret, nil
}

// masterKey returns this domain's master key as raw bytes
func (service *JWT) masterKey() ([]byte, error) {

	const location = "service.JWT.masterKey"

	if service.getMasterKey == nil {
		return nil, derp.Internal(location, "JWT service has no master key")
	}

	masterKey, err := config.DecodeMasterKey(service.getMasterKey())

	if err != nil {
		return nil, derp.Wrap(err, location, "Decoding master key", service.issuer)
	}

	return masterKey, nil
}

// cacheKey keeps an opened key in memory, and empties the cache when it is full
func (service *JWT) cacheKey(keyName string, secret []byte, keyDate int64) {

	if service.cache == nil {
		return
	}

	// A full cache starts over, because a stored key can always be read again
	if service.cache.Size() >= jwtCacheCapacity {
		service.cache.Clear()
	}

	service.cache.Store(keyName, jwtCachedKey{secret: secret, keyDate: keyDate})
}

// collection returns the JWT collection in the database that getServer names
func (service *JWT) collection(ctx context.Context, getServer func() data.Server) (data.Collection, error) {

	const location = "service.JWT.collection"

	// RULE: The database getter must exist
	if getServer == nil {
		return nil, derp.Internal(location, "JWT service has no database")
	}

	server := getServer()

	// RULE: The database must be connected
	if server == nil {
		return nil, derp.Internal(location, "Database is not connected")
	}

	session, err := server.Session(ctx)

	if err != nil {
		return nil, derp.Wrap(err, location, "Connecting to database")
	}

	if session == nil {
		return nil, derp.Internal(location, "Database session is nil. This should never happen.")
	}

	return session.Collection("JWT"), nil
}

// isExpiredJWTKey returns TRUE if a daily key is too old to verify a token.  The permanent key never expires.
func isExpiredJWTKey(keyName string, keyDate int64) bool {

	if keyName == model.JWTKeyNameAPI {
		return false
	}

	return keyDate < jwtKeyCutoff()
}

// jwtKeyCutoff returns the Unix epoch (milliseconds) before which a daily key has expired
func jwtKeyCutoff() int64 {
	return time.Now().Add(-jwtKeyRetention).UnixMilli()
}

// legacyJWTSecret returns the plaintext secret of a legacy key, and the date it was made
func legacyJWTSecret(record *model.JWTKey) ([]byte, int64, error) {

	const location = "service.legacyJWTSecret"

	// RULE: Only a plaintext row can be read.  Rows from before 2024 used another format and have long expired.
	if record.Algorithm != model.JWTKeyAlgorithmPlaintext {
		return nil, 0, derp.Internal(location, "Legacy JWT key is not plaintext", record.KeyName)
	}

	secret, err := hex.DecodeString(record.Encrypted)

	if err != nil {
		return nil, 0, derp.Wrap(err, location, "Decoding legacy JWT key", record.KeyName)
	}

	if len(secret) == 0 {
		return nil, 0, derp.Internal(location, "Legacy JWT key is empty", record.KeyName)
	}

	return secret, record.CreateDate, nil
}
