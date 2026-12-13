package service

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/steranko"
	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// TestJWT_KeyIsSealedAtRest verifies that a stored key holds its secret only in its Vault, sealed
func TestJWT_KeyIsSealedAtRest(t *testing.T) {

	server := mockdb.New()
	service := newTestJWT(server)

	keyName, value, err := service.GetCurrentKey()
	require.NoError(t, err)

	secret, isBytes := value.([]byte)
	require.True(t, isBytes)

	stored := loadStoredJWTKey(t, server, keyName)
	require.Equal(t, model.JWTKeyAlgorithmVault, stored.Algorithm)
	require.Empty(t, stored.Encrypted, "a sealed key keeps no plaintext copy")
	require.True(t, stored.Vault.HasString(model.JWTKeyVaultSecret))
	require.NotContains(t, stored.Vault.Encrypted[model.JWTKeyVaultSecret], hex.EncodeToString(secret))

	// Neither the sealed secret nor a legacy copy is exported
	exported, err := json.Marshal(stored)
	require.NoError(t, err)
	require.NotContains(t, string(exported), "vault")
	require.NotContains(t, string(exported), "encrypted")
}

// TestJWT_WrongMasterKeyCreatesNothing verifies that a key that will not open is an error, and is never replaced
func TestJWT_WrongMasterKeyCreatesNothing(t *testing.T) {

	server := mockdb.New()
	original := newTestJWT(server)

	keyName, _, err := original.GetCurrentKey()
	require.NoError(t, err)

	wrongKey := NewJWT(func() data.Server { return server }, nil, staticMasterKey(otherJWTMasterKey), testJWTHostname, testDomainID)

	_, _, err = wrongKey.GetCurrentKey()
	require.Error(t, err)
	require.False(t, derp.IsNotFound(err))

	require.Equal(t, 1, countStoredJWTKeys(t, server, keyName), "a key that will not open is never replaced")
}

// TestJWT_MissingMasterKeyCreatesNothing verifies that a domain without a usable master key stores no key at all
func TestJWT_MissingMasterKeyCreatesNothing(t *testing.T) {

	for name, masterKey := range map[string]string{
		"Empty":     "",
		"NotHex":    "not a hexadecimal key",
		"TooShort":  "a1b2c3",
		"WrongSize": testJWTMasterKey + "00",
	} {
		t.Run(name, func(t *testing.T) {

			server := mockdb.New()
			service := NewJWT(func() data.Server { return server }, nil, staticMasterKey(masterKey), testJWTHostname, testDomainID)

			_, _, err := service.GetCurrentKey()
			require.Error(t, err)

			_, err = service.NewToken(jwt.MapClaims{"sub": "someone"})
			require.Error(t, err)

			require.Equal(t, 0, countStoredJWTKeys(t, server, time.Now().Format(jwtKeyDateFormat)))
		})
	}
}

// TestJWT_RefusesAnUnsealedKey verifies that a plaintext key in a domain's database is never used or replaced
func TestJWT_RefusesAnUnsealedKey(t *testing.T) {

	server := mockdb.New()
	keyName := time.Now().Format(jwtKeyDateFormat)
	secret := []byte("a plaintext secret that must not be trusted")

	saveLegacyJWTKey(t, server, keyName, secret, model.JWTKeyAlgorithmPlaintext, time.Now())

	service := newTestJWT(server)

	_, _, err := service.GetCurrentKey()
	require.Error(t, err)
	require.False(t, derp.IsNotFound(err))

	token := signWithKey(t, keyName, secret, stampedClaims(t, &service))
	require.Error(t, service.ParseToken(token, &jwt.MapClaims{}))

	require.Equal(t, 1, countStoredJWTKeys(t, server, keyName))
}

// TestJWT_AdoptsTodaysLegacyKey verifies that on the day keys move to each domain, today's legacy key
// is sealed into the domain rather than replaced, so the tokens it already signed still verify
func TestJWT_AdoptsTodaysLegacyKey(t *testing.T) {

	server := mockdb.New()
	common := mockdb.New()
	keyName := time.Now().Format(jwtKeyDateFormat)
	legacySecret := []byte("the key every server signed with this morning")
	madeAt := time.Now().Add(-2 * time.Hour)

	saveLegacyJWTKey(t, common, keyName, legacySecret, model.JWTKeyAlgorithmPlaintext, madeAt)

	service := newTestJWTWithLegacy(server, common)
	earlierToken := signWithKey(t, keyName, legacySecret, stampedClaims(t, &service))

	_, value, err := service.GetCurrentKey()
	require.NoError(t, err)
	require.Equal(t, legacySecret, value)

	// The copy is sealed, and keeps the date the legacy key was made
	stored := loadStoredJWTKey(t, server, keyName)
	require.True(t, stored.IsSealed())
	require.Equal(t, madeAt.UnixMilli(), stored.KeyDate)

	// A token signed before the move still verifies, on this server and on one with nothing cached
	require.NoError(t, service.ParseToken(earlierToken, &jwt.MapClaims{}))

	otherServer := newTestJWTWithLegacy(server, common)
	require.NoError(t, otherServer.ParseToken(earlierToken, &jwt.MapClaims{}))
}

// TestJWT_LegacyLoadFailureCreatesNothing verifies that an unreadable common database never leads to a new key,
// which would strand the tokens that today's legacy key signed
func TestJWT_LegacyLoadFailureCreatesNothing(t *testing.T) {

	server := mockdb.New()
	common := jwtFakeServer{
		Server: mockdb.New(),
		load:   func(data.Collection, exp.Expression, data.Object) error { return derp.Internal("test", "Timeout") },
	}

	service := newTestJWTWithLegacy(server, common)

	_, _, err := service.GetCurrentKey()
	require.Error(t, err)

	require.Equal(t, 0, countStoredJWTKeys(t, server, time.Now().Format(jwtKeyDateFormat)))
}

// TestJWT_CopyLegacyKeys verifies that the upgrade seals every unexpired legacy key into the domain, once
func TestJWT_CopyLegacyKeys(t *testing.T) {

	server := mockdb.New()
	common := mockdb.New()

	recent := []byte("a key from ten days ago")
	recentDate := time.Now().AddDate(0, 0, -10)

	saveLegacyJWTKey(t, common, "today", []byte("a key from this morning"), model.JWTKeyAlgorithmPlaintext, time.Now().Add(-time.Hour))
	saveLegacyJWTKey(t, common, "recent", recent, model.JWTKeyAlgorithmPlaintext, recentDate)
	saveLegacyJWTKey(t, common, "expired", []byte("a key from forty days ago"), model.JWTKeyAlgorithmPlaintext, time.Now().AddDate(0, 0, -40))
	saveLegacyJWTKey(t, common, "otherFormat", []byte("a key in a format nothing reads"), "AES", time.Now().AddDate(0, 0, -5))

	service := newTestJWTWithLegacy(server, common)

	copied, err := service.CopyLegacyKeys(t.Context())
	require.NoError(t, err)
	require.Equal(t, 2, copied)

	require.Equal(t, 1, countStoredJWTKeys(t, server, "today"))
	require.Equal(t, 1, countStoredJWTKeys(t, server, "recent"))
	require.Equal(t, 0, countStoredJWTKeys(t, server, "expired"))
	require.Equal(t, 0, countStoredJWTKeys(t, server, "otherFormat"))

	// The copy keeps its original's date, so the purge ages it correctly
	stored := loadStoredJWTKey(t, server, "recent")
	require.Equal(t, recentDate.UnixMilli(), stored.KeyDate)

	// A token that the legacy key signed verifies on a server with nothing cached
	token := signWithKey(t, "recent", recent, stampedClaims(t, &service))
	fresh := newTestJWTWithLegacy(server, common)
	require.NoError(t, fresh.ParseToken(token, &jwt.MapClaims{}))

	// A second run finds nothing to do
	copied, err = fresh.CopyLegacyKeys(t.Context())
	require.NoError(t, err)
	require.Equal(t, 0, copied)
}

// TestJWT_CopyLegacyKeysWithoutCommonDatabase verifies that a domain with no legacy store copies nothing
func TestJWT_CopyLegacyKeysWithoutCommonDatabase(t *testing.T) {

	service := newTestJWT(mockdb.New())

	copied, err := service.CopyLegacyKeys(t.Context())
	require.NoError(t, err)
	require.Zero(t, copied)
}

// TestJWT_ExpiredKeyVerifiesNothing verifies that a daily key past retention is refused, from the database or the cache
func TestJWT_ExpiredKeyVerifiesNothing(t *testing.T) {

	server := mockdb.New()
	service := newTestJWT(server)
	secret := []byte("a key from long ago")
	oldDate := time.Now().Add(-jwtKeyRetention - time.Hour).UnixMilli()

	_, err := service.store("20200101", secret, oldDate)
	require.NoError(t, err)

	t.Run("FromTheCache", func(t *testing.T) {
		_, err := service.load("20200101")
		require.True(t, derp.IsUnauthorized(err))
	})

	t.Run("FromTheDatabase", func(t *testing.T) {
		fresh := newTestJWT(server)
		_, err := fresh.load("20200101")
		require.True(t, derp.IsUnauthorized(err))

		token := signWithKey(t, "20200101", secret, stampedClaims(t, &fresh))
		require.Error(t, fresh.ParseToken(token, &jwt.MapClaims{}))
	})

	t.Run("JustInsideRetention", func(t *testing.T) {
		recentDate := time.Now().Add(-jwtKeyRetention + time.Hour).UnixMilli()
		_, err := service.store("20200102", secret, recentDate)
		require.NoError(t, err)

		fresh := newTestJWT(server)
		_, err = fresh.load("20200102")
		require.NoError(t, err)
	})
}

// TestJWT_APIKeyNeverExpires verifies that the permanent key is created once and verifies at any age
func TestJWT_APIKeyNeverExpires(t *testing.T) {

	server := mockdb.New()
	service := newTestJWT(server)

	name1, value1, err := service.GetAPIKey()
	require.NoError(t, err)
	require.Equal(t, model.JWTKeyNameAPI, name1)

	fresh := newTestJWT(server)
	name2, value2, err := fresh.GetAPIKey()
	require.NoError(t, err)
	require.Equal(t, name1, name2)
	require.Equal(t, value1, value2)

	todayName, todayValue, err := service.GetCurrentKey()
	require.NoError(t, err)
	require.NotEqual(t, todayName, name1)
	require.NotEqual(t, todayValue, value1, "the permanent key is not today's key")

	// Age alone never expires the permanent key
	require.False(t, isExpiredJWTKey(model.JWTKeyNameAPI, 0))
	require.True(t, isExpiredJWTKey("20200101", 0))
}

// TestJWT_RetentionCoversTheSessionCookie pins jwtKeyRetention to steranko's cookie lifetime plus the day a key signs
func TestJWT_RetentionCoversTheSessionCookie(t *testing.T) {

	service := newTestJWT(mockdb.New())
	sessions := steranko.New(nil, &service)

	recorder := httptest.NewRecorder()
	ctx := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil), recorder)

	claims := model.NewAuthorization()
	require.NoError(t, service.Stamp(&claims))
	require.NoError(t, sessions.SetCookie(ctx, &claims))

	cookies := recorder.Result().Cookies()
	require.Len(t, cookies, 1)

	cookieLifetime := time.Duration(cookies[0].MaxAge) * time.Second
	require.Equal(t, cookieLifetime+24*time.Hour, jwtKeyRetention)
}

/******************************************
 * Helpers
 ******************************************/

// stampedClaims returns claims that name the provided service's domain
func stampedClaims(t *testing.T, service *JWT) jwt.MapClaims {

	t.Helper()

	claims := jwt.MapClaims{"sub": "someone"}
	require.NoError(t, service.Stamp(claims))
	return claims
}

// saveLegacyJWTKey stores a key in the format the common database used before keys moved to each domain
func saveLegacyJWTKey(t *testing.T, server data.Server, keyName string, secret []byte, algorithm string, madeAt time.Time) {

	t.Helper()

	session, err := server.Session(context.Background())
	require.NoError(t, err)

	record := model.NewJWTKey()
	record.KeyName = keyName
	record.Algorithm = algorithm
	record.Encrypted = hex.EncodeToString(secret)
	require.NoError(t, session.Collection("JWT").Save(&record, "Legacy key"))

	// data-mock keeps the pointer it saved, so this backdates the stored record
	record.CreateDate = madeAt.UnixMilli()
}

// loadStoredJWTKey returns the record that a server stores under a key's name
func loadStoredJWTKey(t *testing.T, server data.Server, keyName string) model.JWTKey {

	t.Helper()

	session, err := server.Session(context.Background())
	require.NoError(t, err)

	result := model.NewJWTKey()
	require.NoError(t, session.Collection("JWT").Load(exp.Equal("keyName", keyName), &result))
	return result
}

// countStoredJWTKeys returns how many records a server stores under a key's name
func countStoredJWTKeys(t *testing.T, server data.Server, keyName string) int {

	t.Helper()

	session, err := server.Session(context.Background())
	require.NoError(t, err)

	iterator, err := session.Collection("JWT").Iterator(exp.Equal("keyName", keyName))

	// data-mock reports a collection that was never written as not found
	if derp.IsNotFound(err) {
		return 0
	}

	require.NoError(t, err)

	defer func() { require.NoError(t, iterator.Close()) }()

	count := 0

	for record := model.NewJWTKey(); iterator.Next(&record); record = model.NewJWTKey() {
		count++
	}

	return count
}
