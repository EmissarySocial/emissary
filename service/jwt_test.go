package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/steranko"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

// testJWTHostname is the hostname that newTestJWT signs for
const testJWTHostname = "example.com"

// testDomainID is the DomainID that newTestJWT signs for
const testDomainID = "6750a1b2c3d4e5f6a7b8c9d0"

// otherJWTHostname is a second domain on the same server as testJWTHostname
const otherJWTHostname = "other.example"

// otherDomainID is the DomainID of a second domain on the same server
const otherDomainID = "6750a1b2c3d4e5f6a7b8c9d1"

// testJWTMasterKey is the master key that newTestJWT seals keys with
const testJWTMasterKey = "ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12"

// otherJWTMasterKey is a second, different master key
const otherJWTMasterKey = "cd34cd34cd34cd34cd34cd34cd34cd34cd34cd34cd34cd34cd34cd34cd34cd34"

// newTestJWT returns a JWT service for the test domain, reading keys from the provided server
func newTestJWT(server data.Server) JWT {
	return newTestJWTFor(server, testJWTHostname, testDomainID)
}

// newTestJWTFor returns a JWT service for the provided domain, reading keys from the provided server
func newTestJWTFor(server data.Server, hostname string, domainID string) JWT {
	return NewJWT(func() data.Server { return server }, nil, staticMasterKey(testJWTMasterKey), hostname, domainID)
}

// newTestJWTWithLegacy returns a JWT service for the test domain, with legacy keys in the provided common server
func newTestJWTWithLegacy(server data.Server, common data.Server) JWT {
	return NewJWT(func() data.Server { return server }, func() data.Server { return common }, staticMasterKey(testJWTMasterKey), testJWTHostname, testDomainID)
}

// staticMasterKey returns a master-key getter that always returns the provided key
func staticMasterKey(masterKey string) func() string {
	return func() string { return masterKey }
}

// signWithKey returns a token carrying the provided claims, signed with the provided key
func signWithKey(t *testing.T, keyName string, secret any, claims jwt.MapClaims) string {

	t.Helper()

	token := jwt.NewWithClaims(jwt.SigningMethodHS512, claims)
	token.Header["kid"] = keyName

	result, err := token.SignedString(secret)
	require.NoError(t, err)

	return result
}

// TestJWTKeyServiceInterface verifies that the JWT service satisfies steranko.KeyService
func TestJWTKeyServiceInterface(t *testing.T) {
	var service steranko.KeyService
	jwtService := newTestJWT(mockdb.New())
	service = &jwtService
	require.NotNil(t, service)
}

// TestJWT verifies that signing keys are created, rotated, and looked up by name
func TestJWT(t *testing.T) {

	// Set up mock server and session
	service := newTestJWT(mockdb.New())

	// Create Key1
	name1, value1, err := service.GetCurrentKey()
	require.Nil(t, err)
	require.Equal(t, time.Now().Format(jwtKeyDateFormat), name1)
	require.NotNil(t, value1)

	// Create Key2
	name2, value2, err := service.GetCurrentKey()
	require.Nil(t, err)
	require.Equal(t, time.Now().Format(jwtKeyDateFormat), name2)
	require.NotNil(t, value2)

	// Both values should be the same (because it's still today)
	require.Equal(t, name1, name2)
	require.Equal(t, value1, value2)

	// Let's make a token for this domain with our new key
	claims := jwt.MapClaims{"ima": "claim"}
	require.NoError(t, service.Stamp(claims))

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	token.Header["kid"] = name1

	// Validate that we retrieved the correct key
	value3, err := service.FindKey(token)
	require.Nil(t, err)
	require.Equal(t, value1, value3)
}

// TestJWTCacheHit verifies that a repeated key lookup is served from the in-memory cache
func TestJWTCacheHit(t *testing.T) {

	// Set up mock server and session
	service := newTestJWT(mockdb.New())

	// Create Key1
	name1, value1, err := service.GetCurrentKey()
	require.Nil(t, err)
	require.NotNil(t, value1)

	// The key is cached under its own name
	cached, found := service.cache.Load(name1)
	require.True(t, found)
	require.Equal(t, value1, cached.secret)

	// Create Key2
	name2, value2, err := service.GetCurrentKey()
	require.Nil(t, err)
	require.NotNil(t, value2)

	// Both values should be the same (because it's still today)
	require.Equal(t, name1, name2)
	require.Equal(t, value1, value2)
}

// TestJWTCacheMiss verifies that a key missing from the cache is still resolved from the database
func TestJWTCacheMiss(t *testing.T) {

	// Set up mock server and session
	service := newTestJWT(mockdb.New())

	// Create Key1
	name1, value1, err := service.GetCurrentKey()
	require.Nil(t, err)
	require.NotNil(t, value1)

	// Clear everything from the cache
	// so we have to go to the database
	service.cache.Clear()

	// Create Key2
	name2, value2, err := service.GetCurrentKey()
	require.Nil(t, err)
	require.NotNil(t, value2)

	// Both values should be the same (because it's still today)
	require.Equal(t, name1, name2)
	require.Equal(t, value1, value2)
}

// TestJWTCacheStartsOverWhenFull verifies that the key cache never grows past its capacity
func TestJWTCacheStartsOverWhenFull(t *testing.T) {

	service := newTestJWT(mockdb.New())

	for index := range jwtCacheCapacity {
		service.cacheKey(fmt.Sprintf("key-%d", index), []byte("value"), time.Now().UnixMilli())
	}

	require.Equal(t, jwtCacheCapacity, service.cache.Size())

	service.cacheKey("one-too-many", []byte("value"), time.Now().UnixMilli())
	require.Equal(t, 1, service.cache.Size())
}

// TestJWTIssuer verifies that a hostname is normalized the way the domain registry keys it
func TestJWTIssuer(t *testing.T) {
	require.Equal(t, "example.com", jwtIssuer("example.com"))
	require.Equal(t, "example.com", jwtIssuer("WWW.Example.COM:8080"))
	require.Equal(t, "localhost", jwtIssuer("localhost:8080"))
	require.Equal(t, "", jwtIssuer(""))
}

// TestJWT_Stamp verifies that both kinds of claims are stamped with this domain, and nothing else is
func TestJWT_Stamp(t *testing.T) {

	service := newTestJWTFor(mockdb.New(), "WWW.Example.com:8080", testDomainID)

	t.Run("MapClaims", func(t *testing.T) {
		claims := jwt.MapClaims{"sub": "someone"}
		require.NoError(t, service.Stamp(claims))
		require.Equal(t, "example.com", claims["iss"])
		require.Equal(t, testDomainID, claims["aud"])
	})

	t.Run("Authorization", func(t *testing.T) {
		claims := model.NewAuthorization()
		require.NoError(t, service.Stamp(&claims))
		require.Equal(t, "example.com", claims.Issuer)
		require.Equal(t, jwt.ClaimStrings{testDomainID}, claims.Audience)
	})

	t.Run("NilMap", func(t *testing.T) {
		var claims jwt.MapClaims
		require.Error(t, service.Stamp(claims))
	})

	t.Run("NilAuthorization", func(t *testing.T) {
		var claims *model.Authorization
		require.Error(t, service.Stamp(claims))
	})

	t.Run("OtherClaimsType", func(t *testing.T) {
		require.Error(t, service.Stamp(&jwt.RegisteredClaims{}))
		require.Error(t, service.Stamp(model.NewAuthorization()))
	})
}

// TestJWT_RefusesTokensFromOtherDomains verifies that a token one domain signs verifies on that
// domain and on no other domain, even though every domain reads the same keys
func TestJWT_RefusesTokensFromOtherDomains(t *testing.T) {

	server := mockdb.New()
	domainA := newTestJWT(server)

	others := map[string]JWT{
		"AnotherDomain":       newTestJWTFor(server, otherJWTHostname, otherDomainID),
		"SameHostnameNewID":   newTestJWTFor(server, testJWTHostname, otherDomainID),
		"SameIDOtherHostname": newTestJWTFor(server, otherJWTHostname, testDomainID),
	}

	// Domain A signs an owner's session, as steranko does through SterankoUserService
	session := model.NewAuthorization()
	session.DomainOwner = true
	sessionToken, err := domainA.NewToken(&session)
	require.NoError(t, err)

	// ...and a guest code, checkout, verify-email, or welcome link, which all sign a map
	mapToken, err := domainA.NewToken(jwt.MapClaims{"sub": "someone"})
	require.NoError(t, err)

	// steranko parses every session cookie and Bearer header this way
	parseLikeSteranko := func(service *JWT, token string) error {
		parsed := model.NewAuthorization()
		_, err := jwt.ParseWithClaims(token, &parsed, service.FindKey, steranko.JWTValidMethods())
		return err
	}

	// Domain A accepts its own tokens on every path
	_, err = domainA.ParseString(sessionToken)
	require.NoError(t, err)
	require.NoError(t, domainA.ParseToken(mapToken, &jwt.MapClaims{}))
	require.NoError(t, parseLikeSteranko(&domainA, sessionToken))

	// No other domain accepts them on any path
	for name, other := range others {
		t.Run(name, func(t *testing.T) {
			_, err := other.ParseString(sessionToken)
			require.Error(t, err)

			require.Error(t, other.ParseToken(mapToken, &jwt.MapClaims{}))
			require.Error(t, other.ParseToken(sessionToken, &jwt.MapClaims{}))
			require.Error(t, parseLikeSteranko(&other, sessionToken))
		})
	}
}

// TestJWT_RefusesTokensThatDoNotNameThisDomain verifies that a token signed with the right key is
// still refused unless it names this domain as its only issuer and audience
func TestJWT_RefusesTokensThatDoNotNameThisDomain(t *testing.T) {

	service := newTestJWT(mockdb.New())

	keyName, secret, err := service.GetCurrentKey()
	require.NoError(t, err)

	// The control: a token that names this domain is accepted
	accepted := signWithKey(t, keyName, secret, jwt.MapClaims{"sub": "someone", "iss": testJWTHostname, "aud": testDomainID})
	require.NoError(t, service.ParseToken(accepted, &jwt.MapClaims{}))

	tests := map[string]jwt.MapClaims{
		"NoIssuerOrAudience": {"sub": "someone"},
		"NoAudience":         {"sub": "someone", "iss": testJWTHostname},
		"NoIssuer":           {"sub": "someone", "aud": testDomainID},
		"OtherIssuer":        {"sub": "someone", "iss": otherJWTHostname, "aud": testDomainID},
		"OtherAudience":      {"sub": "someone", "iss": testJWTHostname, "aud": otherDomainID},
		"TwoAudiences":       {"sub": "someone", "iss": testJWTHostname, "aud": []string{testDomainID, otherDomainID}},
		"IssuerNotAString":   {"sub": "someone", "iss": 42, "aud": testDomainID},
		"AudienceNotAString": {"sub": "someone", "iss": testJWTHostname, "aud": 42},
		"IssuerWithPort":     {"sub": "someone", "iss": testJWTHostname + ":8080", "aud": testDomainID},
	}

	for name, claims := range tests {
		t.Run(name, func(t *testing.T) {

			token := signWithKey(t, keyName, secret, claims)

			// FindKey refuses it before it loads a key
			parsed, _, err := jwt.NewParser().ParseUnverified(token, &jwt.MapClaims{})
			require.NoError(t, err)

			_, err = service.FindKey(parsed)
			require.True(t, derp.IsUnauthorized(err), "expected Unauthorized, got %v", err)

			// ...so no verify path accepts it
			_, err = service.ParseString(token)
			require.Error(t, err)
			require.Error(t, service.ParseToken(token, &jwt.MapClaims{}))
		})
	}

	t.Run("NilToken", func(t *testing.T) {
		_, err := service.FindKey(nil)
		require.True(t, derp.IsUnauthorized(err))
	})
}

// TestJWT_RequiresADomain verifies that a JWT service that cannot name its domain or reach its keys
// signs and verifies nothing
func TestJWT_RequiresADomain(t *testing.T) {

	services := map[string]JWT{
		"NoHostname":  newTestJWTFor(mockdb.New(), "", testDomainID),
		"NoDomainID":  newTestJWTFor(mockdb.New(), testJWTHostname, ""),
		"NoDatabase":  NewJWT(nil, nil, staticMasterKey(testJWTMasterKey), testJWTHostname, testDomainID),
		"NoMasterKey": NewJWT(func() data.Server { return mockdb.New() }, nil, nil, testJWTHostname, testDomainID),
		"ZeroValue":   {},
	}

	for name, service := range services {
		t.Run(name, func(t *testing.T) {

			_, _, err := service.GetCurrentKey()
			require.Error(t, err)

			require.Error(t, service.Stamp(jwt.MapClaims{}))

			_, err = service.NewToken(jwt.MapClaims{})
			require.Error(t, err)

			_, err = service.FindKey(jwt.New(jwt.SigningMethodHS512))
			require.Error(t, err)
		})
	}

	t.Run("NilService", func(t *testing.T) {
		var service *JWT
		_, _, err := service.GetCurrentKey()
		require.Error(t, err)
	})
}

// TestJWT_SaveFails verifies that a key the database refused is never cached or used
func TestJWT_SaveFails(t *testing.T) {

	service := newTestJWT(jwtFakeServer{Server: mockdb.New(), save: failingSave})

	// Every attempt fails, not only the first
	for range 2 {
		_, _, err := service.GetCurrentKey()
		require.Error(t, err)
	}

	_, found := service.cache.Load(time.Now().Format(jwtKeyDateFormat))
	require.False(t, found, "a key that was never stored must not be cached")

	_, err := service.NewToken(jwt.MapClaims{"sub": "someone"})
	require.Error(t, err)
}

// TestJWT_LoadFails verifies that a failed load is returned, and never read as a missing key
func TestJWT_LoadFails(t *testing.T) {

	saved := false

	service := newTestJWT(jwtFakeServer{
		Server: mockdb.New(),
		load:   func(data.Collection, exp.Expression, data.Object) error { return derp.Internal("test", "Timeout") },
		save:   func(data.Collection, data.Object) error { saved = true; return nil },
	})

	_, _, err := service.GetCurrentKey()
	require.Error(t, err)
	require.False(t, saved, "a failed load must not create a second key")
}

// TestJWT_AdoptsTheStoredKey verifies that a server that loses the race to store a key uses the winner's
func TestJWT_AdoptsTheStoredKey(t *testing.T) {

	winner := []byte("the key another server stored first")
	sealer := newTestJWT(mockdb.New())

	service := newTestJWT(jwtFakeServer{
		Server: mockdb.New(),
		save: func(collection data.Collection, object data.Object) error {

			// Another server stores its key first, so this save hits the unique index
			attempt, isJWTKey := object.(*model.JWTKey)
			require.True(t, isJWTKey)

			stored := model.NewJWTKey()
			stored.KeyName = attempt.KeyName
			stored.KeyDate = time.Now().UnixMilli()
			require.NoError(t, sealer.seal(&stored, winner))
			require.NoError(t, collection.Save(&stored, "Winner"))

			return derp.Conflict("test", "Duplicate key")
		},
	})

	_, value, err := service.GetCurrentKey()
	require.NoError(t, err)
	require.Equal(t, winner, value)

	cached, found := service.cache.Load(time.Now().Format(jwtKeyDateFormat))
	require.True(t, found)
	require.Equal(t, winner, cached.secret)
}

// TestJWT_ParseToken_RefusalsAreClientErrors verifies that a token that cannot be used is the caller's
// problem, whatever made it unusable
func TestJWT_ParseToken_RefusalsAreClientErrors(t *testing.T) {

	server := mockdb.New()
	service := newTestJWT(server)

	valid, err := service.NewToken(jwt.MapClaims{"sub": "someone", "exp": time.Now().Add(time.Hour).Unix()})
	require.NoError(t, err)

	expired, err := service.NewToken(jwt.MapClaims{"sub": "someone", "exp": time.Now().Add(-time.Minute).Unix()})
	require.NoError(t, err)

	otherDomain := newTestJWTFor(server, otherJWTHostname, otherDomainID)
	foreign, err := otherDomain.NewToken(jwt.MapClaims{"sub": "someone", "exp": time.Now().Add(time.Hour).Unix()})
	require.NoError(t, err)

	// A parser on an empty database has no key for the token
	noKeys := newTestJWT(mockdb.New())

	tests := map[string]struct {
		parser JWT
		token  string
	}{
		"Expired":     {parser: service, token: expired},
		"Altered":     {parser: service, token: valid + "x"},
		"Malformed":   {parser: service, token: "not-a-token"},
		"Empty":       {parser: service, token: ""},
		"OtherDomain": {parser: service, token: foreign},
		"UnknownKey":  {parser: noKeys, token: valid},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			err := test.parser.ParseToken(test.token, &jwt.MapClaims{})
			require.Error(t, err)
			require.True(t, derp.IsUnauthorized(err), "got code %d", derp.ErrorCode(err))
		})
	}
}

// TestJWT_ParseToken_KeyLoadFailureIsServerError verifies that a database that cannot return a token's
// key is reported as a server fault, and never as a bad token
func TestJWT_ParseToken_KeyLoadFailureIsServerError(t *testing.T) {

	server := mockdb.New()
	signer := newTestJWT(server)

	token, err := signer.NewToken(jwt.MapClaims{"sub": "someone", "exp": time.Now().Add(time.Hour).Unix()})
	require.NoError(t, err)

	// A second server, with an empty cache, whose database times out
	parser := newTestJWT(jwtFakeServer{
		Server: server,
		load:   func(data.Collection, exp.Expression, data.Object) error { return derp.Internal("test", "Timeout") },
	})

	err = parser.ParseToken(token, &jwt.MapClaims{})
	require.Error(t, err)
	require.True(t, derp.IsServerError(err), "got code %d", derp.ErrorCode(err))

	// The same token parses once the database answers
	recovered := newTestJWT(server)
	require.NoError(t, recovered.ParseToken(token, &jwt.MapClaims{}))
}

// TestTokenParseError verifies how each kind of parse failure is classified
func TestTokenParseError(t *testing.T) {

	fromKeyFunc := func(keyErr error) error {
		token := jwt.NewWithClaims(jwt.SigningMethodHS512, jwt.MapClaims{"sub": "someone"})
		signed, err := token.SignedString([]byte("key"))
		require.NoError(t, err)

		_, err = jwt.Parse(signed, func(*jwt.Token) (any, error) { return nil, keyErr })
		require.Error(t, err)
		return err
	}

	// A key lookup that failed for a server reason stays a server error
	require.True(t, derp.IsServerError(TokenParseError(fromKeyFunc(derp.Internal("test", "Timeout")), "test")))

	// A key lookup refused because of the token is the token's fault
	require.True(t, derp.IsUnauthorized(TokenParseError(fromKeyFunc(derp.NotFound("test", "No key")), "test")))
	require.True(t, derp.IsUnauthorized(TokenParseError(fromKeyFunc(derp.Unauthorized("test", "Wrong domain")), "test")))

	// golang-jwt's own refusals carry no code, and are the token's fault
	require.True(t, derp.IsUnauthorized(TokenParseError(jwt.ErrTokenExpired, "test")))
	require.True(t, derp.IsUnauthorized(TokenParseError(jwt.ErrTokenSignatureInvalid, "test")))
	require.True(t, derp.IsUnauthorized(TokenParseError(jwt.ErrTokenMalformed, "test")))
}

/******************************************
 * Fakes
 ******************************************/

// failingSave is a jwtFakeServer save that the database always refuses
func failingSave(data.Collection, data.Object) error {
	return derp.Internal("test", "Database refused the write")
}

// jwtFakeServer wraps a data.Server, replacing Load or Save on every collection it hands out
type jwtFakeServer struct {
	data.Server
	load func(collection data.Collection, criteria exp.Expression, object data.Object) error
	save func(collection data.Collection, object data.Object) error
}

// Session implements the data.Server interface, wrapping each session it returns
func (server jwtFakeServer) Session(ctx context.Context) (data.Session, error) {
	session, err := server.Server.Session(ctx)
	return jwtFakeSession{Session: session, server: server}, err
}

// jwtFakeSession wraps a data.Session, wrapping each collection it returns
type jwtFakeSession struct {
	data.Session
	server jwtFakeServer
}

// Collection implements the data.Session interface
func (session jwtFakeSession) Collection(name string) data.Collection {
	return jwtFakeCollection{Collection: session.Session.Collection(name), server: session.server}
}

// jwtFakeCollection wraps a data.Collection, replacing Load and Save when the server says to
type jwtFakeCollection struct {
	data.Collection
	server jwtFakeServer
}

// Load implements the data.Collection interface
func (collection jwtFakeCollection) Load(criteria exp.Expression, object data.Object, options ...option.Option) error {

	if collection.server.load != nil {
		return collection.server.load(collection.Collection, criteria, object)
	}

	return collection.Collection.Load(criteria, object, options...)
}

// Save implements the data.Collection interface
func (collection jwtFakeCollection) Save(object data.Object, note string) error {

	if collection.server.save != nil {
		return collection.server.save(collection.Collection, object)
	}

	return collection.Collection.Save(object, note)
}
