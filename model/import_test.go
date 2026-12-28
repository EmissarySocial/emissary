package model

import (
	"net/url"
	"testing"

	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"golang.org/x/oauth2"
)

// TestImportSchema returns the rosetta schema that describes a TestImport
func TestImportSchema(t *testing.T) {

	group := NewImport()
	s := schema.New(ImportSchema())

	table := []tableTestItem{
		{"importId", "5e5e5e5e5e5e5e5e5e5e5e5e", nil},
		{"userId", "5e5e5e5e5e5e5e5e5e5e5e5b", nil},
		{"stateId", "AUTHORIZING", nil},
		{"sourceId", "@source@source.social", nil},
		{"sourceUrl", "http://source.com/sourceurl", nil},
		{"message", "does eat oats", nil},
		{"totalItems", 7, nil},
		{"completeItems", 5, nil},
	}

	tableTest_Schema(t, &s, &group, table)
}

// TestImportSchema_EveryStateCanBeSet checks that the schema accepts every Import state, and refuses an empty one
func TestImportSchema_EveryStateCanBeSet(t *testing.T) {

	// DO-UNDO and DELETED were missing from the enum, so Undo Import answered 400 (BUG-006023)
	s := schema.New(ImportSchema())

	states := []string{
		ImportStateNew,
		ImportStateDoAuthorize,
		ImportStateAuthorizing,
		ImportStateAuthorizationError,
		ImportStateAuthorized,
		ImportStateDoImport,
		ImportStateImporting,
		ImportStateImportError,
		ImportStateReviewing,
		ImportStateDoMove,
		ImportStateDone,
		ImportStateDoUndo,
		ImportStateDeleted,
	}

	for _, state := range states {
		t.Run(state, func(t *testing.T) {

			record := NewImport()
			record.UserID = primitive.NewObjectID()

			require.NoError(t, s.Set(&record, "stateId", state))
			require.Equal(t, state, record.StateID)
			require.NoError(t, s.Validate(&record))
		})
	}

	// The enum admits the empty string, so Required is what refuses it
	t.Run("empty is not a state", func(t *testing.T) {

		record := NewImport()
		record.UserID = primitive.NewObjectID()
		record.StateID = ""

		require.Error(t, s.Validate(&record))
	})
}

// newTestImportForOAuth returns an Import whose OAuthConfig can build an authorization URL
func newTestImportForOAuth() Import {
	record := NewImport()
	record.OAuthConfig = oauth2.Config{
		ClientID: "https://importer.example/oauth/metadata",
		Endpoint: oauth2.Endpoint{AuthURL: "https://source.example/oauth/authorize"},
	}
	return record
}

// redeemImportCode binds the challenge from the Import's authorization URL to a grant, as the source
// server's authorization endpoint does, then redeems it with the verifier OAuthExchange sends
func redeemImportCode(t *testing.T, record Import) error {
	t.Helper()

	authURL, err := url.Parse(record.OAuthCodeURL())
	require.NoError(t, err)

	query := authURL.Query()
	require.Equal(t, PKCEMethodS256, query.Get("code_challenge_method"))

	grant := NewOAuthUserToken()
	grant.SetPKCEChallenge(query.Get("code_challenge"), query.Get("code_challenge_method"))
	require.True(t, grant.HasPKCEChallenge())

	return grant.VerifyPKCE(string(record.OAuthVerifier))
}

// TestImport_NewOAuthVerifier_SourceAcceptsVerifier checks that the source server redeems every verifier an Import makes
func TestImport_NewOAuthVerifier_SourceAcceptsVerifier(t *testing.T) {

	// Many rounds, because a raw-bytes verifier could pass by chance only with a probability near zero
	for range 500 {
		record := newTestImportForOAuth()
		require.NoError(t, record.NewOAuthVerifier())
		require.NoError(t, redeemImportCode(t, record))
	}
}

// TestImport_NewOAuthVerifier_Syntax checks the verifier against RFC 7636 §4.1 on its own
func TestImport_NewOAuthVerifier_Syntax(t *testing.T) {

	record := NewImport()
	require.NoError(t, record.NewOAuthVerifier())

	verifier := string(record.OAuthVerifier)
	require.Len(t, verifier, 64)
	require.True(t, isValidPKCEVerifier(verifier), "verifier %q", verifier)
}

// TestImport_NewOAuthVerifier_Unique checks that each call replaces the verifier with a new one
func TestImport_NewOAuthVerifier_Unique(t *testing.T) {

	record := NewImport()
	require.NoError(t, record.NewOAuthVerifier())
	first := string(record.OAuthVerifier)

	require.NoError(t, record.NewOAuthVerifier())
	require.NotEqual(t, first, string(record.OAuthVerifier))
}

// TestImport_RawBytesVerifierIsRefused pins why the verifier must be text: the source refuses raw random bytes
func TestImport_RawBytesVerifierIsRefused(t *testing.T) {

	record := newTestImportForOAuth()
	record.OAuthVerifier = []byte{0x00, 0xff, 0x80, 0x7f}
	for len(record.OAuthVerifier) < 64 {
		record.OAuthVerifier = append(record.OAuthVerifier, 0xfe)
	}

	require.Error(t, redeemImportCode(t, record))
}

// TestImport_ClearOAuthToken checks that clearing removes both the token and the verifier
func TestImport_ClearOAuthToken(t *testing.T) {

	record := NewImport()
	require.NoError(t, record.NewOAuthVerifier())
	record.OAuthToken = &oauth2.Token{AccessToken: "access"}

	record.ClearOAuthToken()

	require.Nil(t, record.OAuthToken)
	require.NotNil(t, record.OAuthVerifier)
	require.Empty(t, record.OAuthVerifier)
}

// TestImport_AccessToken reports a missing token instead of dereferencing it
func TestImport_AccessToken(t *testing.T) {

	// A new Import, or one whose move is done, has no token
	record := NewImport()
	token, ok := record.AccessToken()
	require.False(t, ok)
	require.Empty(t, token)

	record.OAuthToken = &oauth2.Token{AccessToken: "abc123"}
	record.ClearOAuthToken()
	_, ok = record.AccessToken()
	require.False(t, ok)

	// A connected Import hands back its token
	record.OAuthToken = &oauth2.Token{AccessToken: "abc123"}
	token, ok = record.AccessToken()
	require.True(t, ok)
	require.Equal(t, "abc123", token)
}
