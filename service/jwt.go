package service

import (
	"context"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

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

// jwtKeyDateFormat names each day's signing key, which every domain on the server shares
const jwtKeyDateFormat = "20060102"

// jwtCacheCapacity is how many keys one domain keeps in memory before it starts over
const jwtCacheCapacity = 128

// JWT is one domain's service that signs and verifies JSON Web Tokens.  Every token
// it signs names this domain, and it accepts no token that names another.
type JWT struct {
	getCommonDatabase func() data.Server         // read LIVE on every use, because a config reload can reconnect the common database
	cache             *xsync.Map[string, []byte] // keys already loaded; a stored key never changes
	issuer            string                     // this domain's hostname, written into every token as "iss"
	audience          string                     // this domain's DomainID, written into every token as "aud"
}

// NewJWT returns the JWT service for one domain, which reads its keys through getCommonDatabase
func NewJWT(getCommonDatabase func() data.Server, hostname string, domainID string) JWT {
	return JWT{
		getCommonDatabase: getCommonDatabase,
		cache:             xsync.NewMap[string, []byte](),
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

	if service.getCommonDatabase == nil {
		return derp.Internal(location, "JWT service has no database", service.issuer)
	}

	return nil
}

/******************************************
 * sternako.KeyService Methods
 ******************************************/

// GetCurrentKey returns the name and value of today's signing key, creating it if necessary.
// This method is a part of the steranko.KeyService interface.
func (service *JWT) GetCurrentKey() (string, any, error) {

	const location = "service.JWT.GetCurrentKey"

	if err := service.validate(); err != nil {
		return "", nil, derp.Wrap(err, location, "Validating JWT service")
	}

	// New keys are generated for each day
	keyName := time.Now().Format(jwtKeyDateFormat)

	// If the key exists in the cache or database, then return it
	plaintext, err := service.load(keyName)

	if err == nil {
		return keyName, plaintext, nil
	}

	// RULE: Only a missing key is created.  Any other failure is returned, so a lost
	// connection never creates a second key under a name that already has one (BUG-305)
	if !derp.IsNotFound(err) {
		return "", nil, derp.Wrap(err, location, "Loading JWT key", keyName)
	}

	// Today's key does not exist yet, so make it
	plaintext, err = service.create(keyName)

	if err != nil {
		return "", nil, derp.Wrap(err, location, "Creating JWT key", keyName)
	}

	// Return the new key to the caller
	return keyName, plaintext, nil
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
	plaintext, err := service.load(keyName)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading JWT Key", keyName)
	}

	// Return the key plaintext
	return plaintext, nil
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
 * Database Methods
 ******************************************/

// collection returns the JWT collection in the common database
func (service *JWT) collection(ctx context.Context) (data.Collection, error) {

	const location = "service.JWT.collection"

	// RULE: The database getter must exist
	if service.getCommonDatabase == nil {
		return nil, derp.Internal(location, "JWT service has no database")
	}

	server := service.getCommonDatabase()

	// RULE: The common database must be connected
	if server == nil {
		return nil, derp.Internal(location, "Common database is not connected")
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

// create stores a new key, and returns whichever key the database holds under its name
func (service *JWT) create(keyName string) ([]byte, error) {

	const location = "service.JWT.create"

	// Generate Key Plaintext
	plaintext, err := random.GenerateBytes(128)

	if err != nil {
		return nil, derp.Wrap(err, location, "Generating random bytes")
	}

	// Get encrypted value of the key
	encrypted, err := service.encrypt(plaintext)

	if err != nil {
		return nil, derp.Wrap(err, location, "Encrypting JWT key")
	}

	// Set the plaintext value of the key
	record := model.NewJWTKey()
	record.Algorithm = "PLAINTEXT"
	record.KeyName = keyName
	record.Encrypted = hex.EncodeToString(encrypted)

	// Create a request context that times out after 30 seconds
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)

	defer cancel()

	// Save the key to the database
	collection, err := service.collection(ctx)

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
	service.cacheKey(keyName, plaintext)

	// Return the plaintext value of the key
	return plaintext, nil
}

// load retrieves a key from the cache or database, and decrypts it.
// A key that is not stored returns a NotFound error.
func (service *JWT) load(keyName string) ([]byte, error) {

	const location = "service.JWT.load"

	// If the key is in the cache, then return it
	if service.cache != nil {
		if plaintext, exists := service.cache.Load(keyName); exists {
			return plaintext, nil
		}
	}

	// Create a request context that times out after 30 seconds
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)

	defer cancel()

	// Try to load the key from the database
	collection, err := service.collection(ctx)

	if err != nil {
		return nil, derp.Wrap(err, location, "Connecting to JWT collection")
	}

	criteria := exp.Equal("keyName", keyName)
	jwtKey := model.NewJWTKey()

	if err := collection.Load(criteria, &jwtKey); err != nil {
		return nil, derp.Wrap(err, location, "Loading JWT key", keyName)
	}

	// Decode Base64 text into a slice of bytes
	encrypted, err := hex.DecodeString(jwtKey.Encrypted)

	if err != nil {
		return nil, derp.Wrap(err, location, "Decoding base64 key", keyName)
	}

	// Decrypt the encrypted value into a usable plaintext
	plaintext, err := service.decrypt(encrypted)

	if err != nil {
		return nil, derp.Wrap(err, location, "Decrypting JWT key", keyName)
	}

	// Save the plaintext in the memory cache
	service.cacheKey(keyName, plaintext)

	// Return the plaintext to the rest of the application
	return plaintext, nil
}

// cacheKey keeps a stored key in memory, and empties the cache when it is full
func (service *JWT) cacheKey(keyName string, plaintext []byte) {

	if service.cache == nil {
		return
	}

	// A full cache starts over, because a stored key can always be read again
	if service.cache.Size() >= jwtCacheCapacity {
		service.cache.Clear()
	}

	service.cache.Store(keyName, plaintext)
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
		return derp.Wrap(err, location, "Parsing JSON Web Token")
	}

	// You're so beautiful.
	return nil
}

/******************************************
 * Encryption Methods
 ******************************************/

// encrypt converts a plaintext JWT key into the form that is stored in the collection.
func (service *JWT) encrypt(plaintext []byte) ([]byte, error) {

	// TODO: BUG-13: JWT keys are stored WITHOUT encryption.  Restoring the
	// Key-Encrypting-Key feature requires an AES-GCM implementation (plain AES
	// truncates at the block boundary) and a decision on where the KEK comes from,
	// since the unused server-wide masterKey was removed in BUG-110.
	return plaintext, nil
}

// decrypt converts a stored JWT key back into its plaintext form.
func (service *JWT) decrypt(encrypted []byte) ([]byte, error) {

	// Pass-through until the Key-Encrypting-Key feature is restored (see encrypt above)
	return encrypted, nil
}
