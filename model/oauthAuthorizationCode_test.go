package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestInitCode mints a code that parses back to its grant, matches only its own secret, and stores no secret
func TestInitCode(t *testing.T) {

	grant := NewOAuthUserToken()
	require.Empty(t, grant.Code(), "a new grant has no code until one is minted")
	require.NoError(t, grant.InitCode())

	code := grant.Code()
	grantID, secret, err := ParseAuthorizationCode(code)
	require.NoError(t, err)
	require.Equal(t, grant.OAuthUserTokenID, grantID)
	require.True(t, grant.MatchCode(secret))

	// RULE: Only the hash is stored, never the secret
	require.Equal(t, hashRefreshSecret(secret), grant.CodeHash)
	require.NotContains(t, grant.CodeHash, secret)

	// RULE: The secret carries 32 random bytes, base64url without padding
	require.Len(t, secret, 43)
	require.NotContains(t, secret, ".")
}

// TestInitCode_EveryCodeIsUnrelated mints codes for back-to-back grants, and requires secrets that share nothing
func TestInitCode_EveryCodeIsUnrelated(t *testing.T) {

	seen := map[string]bool{}

	for range 100 {

		grant := NewOAuthUserToken()
		require.NoError(t, grant.InitCode())

		_, secret, err := ParseAuthorizationCode(grant.Code())
		require.NoError(t, err)
		require.False(t, seen[secret], "a secret repeated")
		seen[secret] = true

		// RULE: The secret is not derived from the grant's ID
		require.NotContains(t, secret, grant.OAuthUserTokenID.Hex())
	}
}

// TestInitCode_ReplacesTheCode mints twice, and requires the first code to stop matching
func TestInitCode_ReplacesTheCode(t *testing.T) {

	grant := NewOAuthUserToken()
	require.NoError(t, grant.InitCode())
	_, first, err := ParseAuthorizationCode(grant.Code())
	require.NoError(t, err)

	require.NoError(t, grant.InitCode())
	_, second, err := ParseAuthorizationCode(grant.Code())
	require.NoError(t, err)

	require.NotEqual(t, first, second)
	require.False(t, grant.MatchCode(first))
	require.True(t, grant.MatchCode(second))
}

// TestMatchCode refuses every secret but the one the grant's hash was made from
func TestMatchCode(t *testing.T) {

	grant := NewOAuthUserToken()
	grant.CodeHash = hashRefreshSecret("the-secret")

	require.True(t, grant.MatchCode("the-secret"))
	require.False(t, grant.MatchCode("the-secreT"))
	require.False(t, grant.MatchCode("the-secret "))
	require.False(t, grant.MatchCode(""))
	require.False(t, grant.MatchCode(grant.CodeHash), "the hash is not itself a secret")

	// RULE: A grant with no code matches nothing, not even an empty secret
	codeless := NewOAuthUserToken()
	require.False(t, codeless.MatchCode(""))
	require.False(t, codeless.MatchCode("the-secret"))
	require.False(t, codeless.MatchCode(hashRefreshSecret("")))
}

// TestCode_IsNotPersisted confirms a loaded grant carries the hash but not the code
func TestCode_IsNotPersisted(t *testing.T) {

	grant := NewOAuthUserToken()
	require.NoError(t, grant.InitCode())

	field, ok := grant.GetPointer("codeHash")
	require.True(t, ok)
	require.Equal(t, &grant.CodeHash, field)

	// A copy rebuilt from stored fields, as a load would make it
	loaded := NewOAuthUserToken()
	loaded.OAuthUserTokenID = grant.OAuthUserTokenID
	loaded.CodeHash = grant.CodeHash
	require.Empty(t, loaded.Code())

	_, secret, err := ParseAuthorizationCode(grant.Code())
	require.NoError(t, err)
	require.True(t, loaded.MatchCode(secret))
}

// TestParseAuthorizationCode accepts only "<grant id>.<secret>", and refuses every other shape
func TestParseAuthorizationCode(t *testing.T) {

	id := primitive.NewObjectID()

	// refused requires the code to be refused, with no part returned
	refused := func(t *testing.T, code string) {
		t.Helper()
		grantID, secret, err := ParseAuthorizationCode(code)
		require.Error(t, err, "code %q", code)
		require.Equal(t, primitive.NilObjectID, grantID)
		require.Empty(t, secret)
	}

	t.Run("RoundTrip", func(t *testing.T) {
		grantID, secret, err := ParseAuthorizationCode(BuildAuthorizationCode(id, "abc-DEF_123"))
		require.NoError(t, err)
		require.Equal(t, id, grantID)
		require.Equal(t, "abc-DEF_123", secret)
	})

	t.Run("OldFormat", func(t *testing.T) {
		refused(t, id.Hex())
	})

	t.Run("Empty", func(t *testing.T) {
		refused(t, "")
		refused(t, ".")
	})

	t.Run("MissingSecret", func(t *testing.T) {
		refused(t, id.Hex()+".")
	})

	t.Run("MissingGrantID", func(t *testing.T) {
		refused(t, ".secret")
	})

	t.Run("BadGrantID", func(t *testing.T) {
		refused(t, "not-an-objectid.secret")
		refused(t, strings.ToUpper(id.Hex())+"x.secret")
	})

	t.Run("RefreshToken", func(t *testing.T) {
		refused(t, BuildRefreshToken(id, 1, "secret"))
	})

	t.Run("ExtraDots", func(t *testing.T) {
		refused(t, id.Hex()+".secret.")
		refused(t, id.Hex()+"..secret")
	})
}

// FuzzParseAuthorizationCode requires an error or a valid grant ID with a dotless, non-empty secret that rebuilds the code
func FuzzParseAuthorizationCode(f *testing.F) {

	id := primitive.NewObjectID()
	f.Add(BuildAuthorizationCode(id, "abc-DEF_123"))
	f.Add(id.Hex())
	f.Add(BuildRefreshToken(id, 1, "secret"))
	f.Add("")
	f.Add(".")
	f.Add("\xff\xfe.secret")
	f.Add(strings.Repeat(".", 1000))

	f.Fuzz(func(t *testing.T, code string) {

		grantID, secret, err := ParseAuthorizationCode(code)

		if err != nil {
			require.Equal(t, primitive.NilObjectID, grantID)
			require.Empty(t, secret)
			return
		}

		require.NotEmpty(t, secret)
		require.NotContains(t, secret, ".")
		require.True(t, strings.HasSuffix(code, "."+secret), "the secret is the code's tail, unchanged")
		require.Equal(t, strings.ToLower(code), strings.ToLower(BuildAuthorizationCode(grantID, secret)))
	})
}
