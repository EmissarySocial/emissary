package service

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/sliceof"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// newTestOAuthUserTokenService wires an OAuthUserToken service against an in-memory
// mock database, with a working JWT service for minting access tokens.
func newTestOAuthUserTokenService(t *testing.T) (*OAuthUserToken, data.Session) {

	t.Helper()

	server := mockdb.New()

	session, err := server.Session(context.Background())
	require.Nil(t, err)

	jwtService := newTestJWT(server)

	tokenService := NewOAuthUserToken()
	tokenService.jwtService = &jwtService
	tokenService.host = "https://example.com"

	return &tokenService, session
}

// newTestGrant builds a valid, unsaved ("new") code grant, with its authorization code minted
func newTestGrant(t *testing.T) model.OAuthUserToken {
	t.Helper()
	grant := model.NewOAuthUserToken()
	grant.UserID = primitive.NewObjectID()
	grant.ClientID = primitive.NewObjectID()
	grant.Scopes = append(grant.Scopes, "read", "write")
	require.NoError(t, grant.InitCode())
	return grant
}

// persistTestGrant inserts a fresh grant (as the authorize step would), so its
// journal carries a current CreateDate and later Saves update in place.
func persistTestGrant(t *testing.T, service *OAuthUserToken, session data.Session) model.OAuthUserToken {
	t.Helper()
	grant := newTestGrant(t)
	require.Nil(t, service.Save(session, &grant, "create"))
	return grant
}

// newReplicaSetOAuthUserTokenService wires an OAuthUserToken service against a throwaway database on
// the local replica set, because redeeming a code is a conditional update that the mock cannot run
func newReplicaSetOAuthUserTokenService(t *testing.T) (*OAuthUserToken, data.Server, data.Session) {

	t.Helper()

	server, session := newReplicaSetSession(t)

	jwtService := newTestJWT(server)

	tokenService := NewOAuthUserToken()
	tokenService.jwtService = &jwtService
	tokenService.host = "https://example.com"

	return &tokenService, server, session
}

// issueTestTokens gives a saved grant its first access and refresh tokens, as a redeemed code
// would, without redeeming one
func issueTestTokens(t *testing.T, service *OAuthUserToken, session data.Session, grant *model.OAuthUserToken) {

	t.Helper()

	require.Nil(t, service.mintInitialTokens(grant, time.Now()))
	grant.CodeRedeemed = true
	require.Nil(t, service.Save(session, grant, "issue"))
}

// TestExchangeCode verifies that an authorization code is redeemable exactly once
func TestExchangeCode(t *testing.T) {

	service, _, session := newReplicaSetOAuthUserTokenService(t)
	grant := persistTestGrant(t, service, session)

	// A copy loaded before the redemption, as a second server would hold it
	stale := model.NewOAuthUserToken()
	require.Nil(t, service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, &stale))

	require.Nil(t, service.ExchangeCode(session, &grant))

	// The code is now consumed.
	require.True(t, grant.CodeRedeemed)

	// An access token was minted.
	require.NotEmpty(t, grant.Token)

	// A generation-1 refresh token was minted, embedding this grant's ID.
	require.NotEmpty(t, grant.RefreshToken)
	gotID, gotGen, _, err := model.ParseRefreshToken(grant.RefreshToken)
	require.Nil(t, err)
	require.Equal(t, grant.OAuthUserTokenID, gotID)
	require.Equal(t, 1, gotGen)
	require.Equal(t, 1, grant.Generation)

	// The stored grant carries the redemption and the refresh hash
	stored := model.NewOAuthUserToken()
	require.Nil(t, service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, &stored))
	require.True(t, stored.CodeRedeemed)
	require.Equal(t, grant.RefreshHash, stored.RefreshHash)

	// RULE: the code is single-use — a second exchange must fail, and revokes the grant
	require.NotNil(t, service.ExchangeCode(session, &grant))
	require.True(t, derp.IsNotFound(service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, &stored)), "a reused code revokes its grant")

	// RULE: ...and the database refuses it even to a copy that still reads the code as unused
	require.False(t, stale.CodeRedeemed)
	err = service.ExchangeCode(session, &stale)
	require.NotNil(t, err)
	require.True(t, derp.IsBadRequest(err), "a spent code is the client's mistake, not a server fault")
	require.Empty(t, stale.Token, "the refused copy mints nothing")
}

// TestExchangeCode_TwoServersRedeemOneCode races two redemptions of one code, sharing nothing but the
// database, and requires exactly one of them to win every time, with or without a transaction
func TestExchangeCode_TwoServersRedeemOneCode(t *testing.T) {

	service, server, session := newReplicaSetOAuthUserTokenService(t)

	// redeem loads its own copy of the grant, as each server's request would, and redeems it
	redeem := func(session data.Session, grant model.OAuthUserToken) error {

		copied := model.NewOAuthUserToken()
		if err := service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, &copied); err != nil {
			return err
		}

		return service.ExchangeCode(session, &copied)
	}

	// Every POST runs in a transaction, where a write conflict retries the loser
	inTransaction := func(grant model.OAuthUserToken) error {
		_, err := server.WithTransaction(context.Background(), func(txn data.Session) (any, error) {
			return nil, redeem(txn, grant)
		})
		return err
	}

	// RULE: Single use must not depend on the caller opening a transaction
	inSession := func(grant model.OAuthUserToken) error {
		plain, err := server.Session(context.Background())
		if err != nil {
			return err
		}
		defer plain.Close()
		return redeem(plain, grant)
	}

	for name, attempt := range map[string]func(model.OAuthUserToken) error{"transaction": inTransaction, "session": inSession} {

		t.Run(name, func(t *testing.T) {

			for round := range 10 {

				grant := persistTestGrant(t, service, session)
				start := make(chan struct{})
				results := make(chan error, 2)

				for range 2 {
					go func() {
						<-start
						results <- attempt(grant)
					}()
				}

				close(start)

				var redeemed, refused int
				for range 2 {
					if err := <-results; err == nil {
						redeemed++
					} else if derp.IsBadRequest(err) {
						refused++
					}
				}

				require.Equal(t, 1, redeemed, "round %d: exactly one server redeems the code", round)
				require.Equal(t, 1, refused, "round %d: the other is refused as a spent code", round)
			}
		})
	}
}

// TestExchangeCode_IdentityOnly verifies that a grant with no scope spends its code and mints nothing
func TestExchangeCode_IdentityOnly(t *testing.T) {

	service, _, session := newReplicaSetOAuthUserTokenService(t)

	grant := newTestGrant(t)
	grant.Scopes = sliceof.String{""} // what an authorization request with no scope stores
	require.Nil(t, service.Save(session, &grant, "create"))

	require.Nil(t, service.ExchangeCode(session, &grant))
	require.True(t, grant.CodeRedeemed)
	require.Empty(t, grant.Token, "IndieAuth §5.3.3: no access token without a scope")
	require.Empty(t, grant.RefreshToken)

	stored := model.NewOAuthUserToken()
	require.Nil(t, service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, &stored))
	require.True(t, stored.CodeRedeemed, "the code is spent")
	require.Empty(t, stored.RefreshHash, "nothing can be refreshed")

	// The code is still single-use, and a reuse revokes the grant
	stale := model.NewOAuthUserToken()
	stale.OAuthUserTokenID = grant.OAuthUserTokenID
	stale.CreateDate = grant.CreateDate
	stale.CodeHash = grant.CodeHash
	require.NotNil(t, service.ExchangeCode(session, &stale))
	require.True(t, derp.IsNotFound(service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, &stored)))
}

// TestExchangeCode_RevokedGrant verifies that a code whose grant was revoked cannot be redeemed
func TestExchangeCode_RevokedGrant(t *testing.T) {

	service, _, session := newReplicaSetOAuthUserTokenService(t)
	grant := persistTestGrant(t, service, session)

	// A copy loaded before the revocation
	stale := grant
	require.Nil(t, service.Delete(session, &grant, "revoked"))

	err := service.ExchangeCode(session, &stale)
	require.NotNil(t, err)
	require.True(t, derp.IsBadRequest(err))
	require.Empty(t, stale.Token)
}

// TestExchangeCode_Expired verifies that an expired code is rejected and never consumed
func TestExchangeCode_Expired(t *testing.T) {

	service, session := newTestOAuthUserTokenService(t)
	grant := newTestGrant(t)

	// Age the code past its TTL.
	grant.CreateDate = time.Now().Add(-model.OAuthCodeLifetime - time.Minute).UnixMilli()

	require.NotNil(t, service.ExchangeCode(session, &grant))
	require.False(t, grant.CodeRedeemed, "an expired code is never consumed")
}

// TestRedeemCode verifies that redeeming a code spends it once and mints nothing, whatever scope the grant carries
func TestRedeemCode(t *testing.T) {

	service, _, session := newReplicaSetOAuthUserTokenService(t)
	grant := persistTestGrant(t, service, session)

	// A copy loaded before the redemption, as a second server would hold it
	stale := model.NewOAuthUserToken()
	require.Nil(t, service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, &stale))

	require.Nil(t, service.RedeemCode(session, &grant))
	require.True(t, grant.CodeRedeemed)
	require.Empty(t, grant.Token, "a scoped grant still mints no access token here")
	require.Empty(t, grant.RefreshToken)

	// The stored code is spent, and the grant keeps nothing to refresh
	stored := model.NewOAuthUserToken()
	require.Nil(t, service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, &stored))
	require.True(t, stored.CodeRedeemed)
	require.Empty(t, stored.RefreshHash)

	// RULE: A spent code cannot then be exchanged for tokens, even by a copy that reads it as unused
	err := service.ExchangeCode(session, &stale)
	require.NotNil(t, err)
	require.True(t, derp.IsBadRequest(err), "a spent code is the client's mistake, not a server fault")
	require.Empty(t, stale.Token)
}

// TestRedeemCode_ReuseRevokes redeems a code, presents it again, and requires the grant and its refresh token to be gone
func TestRedeemCode_ReuseRevokes(t *testing.T) {

	service, _, session := newReplicaSetOAuthUserTokenService(t)
	grant := persistTestGrant(t, service, session)
	require.Nil(t, service.ExchangeCode(session, &grant))
	refreshID, _, _, err := model.ParseRefreshToken(grant.RefreshToken)
	require.Nil(t, err)

	// The second presentation loads its own copy, as the token endpoint would
	replayed := model.NewOAuthUserToken()
	require.Nil(t, service.LoadByClientAndID(session, grant.OAuthUserTokenID, grant.ClientID, &replayed))

	err = service.RedeemCode(session, &replayed)
	require.True(t, derp.IsBadRequest(err), "a reused code is the client's mistake: %v", err)
	require.Equal(t, "Authorization code has already been used; grant revoked", derp.Message(err))

	// RULE: The first redemption's refresh token no longer finds its grant
	stored := model.NewOAuthUserToken()
	require.True(t, derp.IsNotFound(service.LoadByClientAndID(session, refreshID, grant.ClientID, &stored)))
}

// TestRedeemCode_Codeless refuses a grant that was never given a code, and leaves it alive
func TestRedeemCode_Codeless(t *testing.T) {

	service, session := newTestOAuthUserTokenService(t)

	for _, redeemed := range []bool{false, true} {

		grant := newTestGrant(t)
		grant.CodeHash = ""
		grant.CodeRedeemed = redeemed
		require.Nil(t, service.Save(session, &grant, "create"))

		err := service.RedeemCode(session, &grant)
		require.True(t, derp.IsBadRequest(err))
		require.Equal(t, "Grant has no authorization code", derp.Message(err))
		require.False(t, grant.IsDeleted(), "codeRedeemed=%v: nothing is revoked", redeemed)
	}
}

// TestCreate_MintsACode issues a code grant and an implicit grant, and requires a random code on the first alone
func TestCreate_MintsACode(t *testing.T) {

	service, _, session := newReplicaSetOAuthUserTokenService(t)

	client := model.NewOAuthClient()
	client.ClientSecret = "secret"
	client.RedirectURIs = append(client.RedirectURIs, "https://client.example/callback")
	client.Scopes = append(client.Scopes, "read")
	authorization := model.Authorization{UserID: primitive.NewObjectID()}

	t.Run("code", func(t *testing.T) {
		request := model.OAuthAuthorizationRequest{ResponseType: "code", ClientID: client.ClientID.Hex()}
		grant, err := service.Create(session, client, authorization, request)
		require.Nil(t, err)

		grantID, secret, err := model.ParseAuthorizationCode(grant.Code())
		require.Nil(t, err)
		require.Equal(t, grant.OAuthUserTokenID, grantID)

		// RULE: The stored grant matches the code's secret, and does not carry the code itself
		stored := model.NewOAuthUserToken()
		require.Nil(t, service.LoadByID(session, authorization.UserID, grant.OAuthUserTokenID, &stored))
		require.True(t, stored.MatchCode(secret))
		require.Empty(t, stored.Code())
		require.NotContains(t, stored.CodeHash, secret)
	})

	t.Run("token", func(t *testing.T) {
		request := model.OAuthAuthorizationRequest{ResponseType: "token", ClientID: client.ClientID.Hex(), Scope: "read"}
		grant, err := service.Create(session, client, authorization, request)
		require.Nil(t, err)
		require.Empty(t, grant.Code())
		require.Empty(t, grant.CodeHash)
	})
}

// requireNoGrantSecrets fails if the error carries the grant's code secret, its code hash, or the PKCE challenge
func requireNoGrantSecrets(t *testing.T, err error, grant model.OAuthUserToken, challenge string) {

	t.Helper()

	_, secret, parseErr := model.ParseAuthorizationCode(grant.Code())
	require.Nil(t, parseErr)

	secretcheck.RequireAbsent(t, err, challenge)
	secretcheck.RequireAbsent(t, err, secret)
	secretcheck.RequireAbsent(t, err, grant.CodeHash)
}

// TestRedeemCode_Expired verifies that an expired code is refused before the database, and never spent
func TestRedeemCode_Expired(t *testing.T) {

	service, session := newTestOAuthUserTokenService(t)
	grant := newTestGrant(t)
	grant.CreateDate = time.Now().Add(-model.OAuthCodeLifetime - time.Minute).UnixMilli()

	err := service.RedeemCode(session, &grant)
	require.NotNil(t, err)
	require.True(t, derp.IsBadRequest(err))
	require.False(t, grant.CodeRedeemed)
}

// TestRefreshGrant_Rotate verifies that refreshing a grant advances its generation and rotates its secret
func TestRefreshGrant_Rotate(t *testing.T) {

	service, session := newTestOAuthUserTokenService(t)
	grant := persistTestGrant(t, service, session)
	issueTestTokens(t, service, session, &grant)

	// Capture the generation-1 refresh secret.
	_, _, secret1, err := model.ParseRefreshToken(grant.RefreshToken)
	require.Nil(t, err)

	// Refresh with the current secret.
	require.Nil(t, service.RefreshGrant(session, &grant, 1, secret1, ""))

	// The grant rotated to generation 2 with a fresh pair.
	require.Equal(t, 2, grant.Generation)
	require.NotEmpty(t, grant.Token)
	_, gotGen, secret2, err := model.ParseRefreshToken(grant.RefreshToken)
	require.Nil(t, err)
	require.Equal(t, 2, gotGen)
	require.NotEqual(t, secret1, secret2, "the refresh secret rotated")
}

// TestRefreshGrant_GarbageSecret verifies that a wrong secret is rejected without revoking the grant
func TestRefreshGrant_GarbageSecret(t *testing.T) {

	service, session := newTestOAuthUserTokenService(t)
	grant := persistTestGrant(t, service, session)
	issueTestTokens(t, service, session, &grant)

	// A wrong secret at the current generation is invalid_grant — NOT a reuse alarm.
	require.NotNil(t, service.RefreshGrant(session, &grant, 1, "garbage-secret", ""))

	// The grant survives (was not revoked).
	require.False(t, grant.IsDeleted())
}

// TestRefreshGrant_ReuseRevokes verifies that replaying a spent refresh secret revokes the whole grant
func TestRefreshGrant_ReuseRevokes(t *testing.T) {

	service, session := newTestOAuthUserTokenService(t)
	grant := persistTestGrant(t, service, session)
	issueTestTokens(t, service, session, &grant)

	_, _, secret1, err := model.ParseRefreshToken(grant.RefreshToken)
	require.Nil(t, err)

	// Rotate to generation 2.
	require.Nil(t, service.RefreshGrant(session, &grant, 1, secret1, ""))

	// Force the prior secret past the grace window, then present it again.
	grant.RotatedAt = time.Now().Add(-model.OAuthRefreshGracePeriod - time.Minute).Unix()

	err = service.RefreshGrant(session, &grant, 1, secret1, "")
	require.NotNil(t, err, "reuse of a superseded secret is rejected")

	// The grant was revoked — it is gone from the datastore.
	reloaded := model.NewOAuthUserToken()
	require.NotNil(t, service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, &reloaded), "the grant is revoked on reuse")
}

// TestRefreshGrant_ScopeNarrowing verifies which scope changes a refresh request may ask for
func TestRefreshGrant_ScopeNarrowing(t *testing.T) {

	service, session := newTestOAuthUserTokenService(t)

	t.Run("narrowing to a subset is allowed", func(t *testing.T) {
		grant := persistTestGrant(t, service, session) // scopes: read write
		issueTestTokens(t, service, session, &grant)
		_, _, secret, _ := model.ParseRefreshToken(grant.RefreshToken)

		require.Nil(t, service.RefreshGrant(session, &grant, 1, secret, "read"))
		require.Equal(t, "read", grant.JSONResponse()["scope"], "the issued token carries only the narrowed scope")
	})

	t.Run("widening beyond the grant is rejected", func(t *testing.T) {
		grant := newTestGrant(t)
		grant.Scopes = grant.Scopes[:0]
		grant.Scopes = append(grant.Scopes, "read") // grant only read
		require.Nil(t, service.Save(session, &grant, "create"))
		issueTestTokens(t, service, session, &grant)
		_, _, secret, _ := model.ParseRefreshToken(grant.RefreshToken)

		require.NotNil(t, service.RefreshGrant(session, &grant, 1, secret, "read write"))
	})
}

// TestCreate_CopiesMastodonAPIClient confirms a grant records whether its Client is a Mastodon app
func TestCreate_CopiesMastodonAPIClient(t *testing.T) {

	for _, mastodonApp := range []bool{true, false} {

		service, session := newTestOAuthUserTokenService(t)

		client := model.NewOAuthClient()
		client.ClientSecret = "secret"
		client.RedirectURIs = append(client.RedirectURIs, "icecubesapp://oauth")
		client.Scopes = append(client.Scopes, "read", "write")
		client.MastodonAPIClient = mastodonApp

		authorization := model.Authorization{UserID: primitive.NewObjectID()}
		request := model.OAuthAuthorizationRequest{ResponseType: "code", ClientID: client.ClientID.Hex()}

		grant, err := service.Create(session, client, authorization, request)
		require.Nil(t, err)
		require.Equal(t, mastodonApp, grant.MastodonAPIClient)

		// The flag is saved with the grant, so token minting can read it later. The mock database
		// cannot match the inlined deleteDate, so this reads the record by _id directly.
		saved := model.NewOAuthUserToken()
		require.Nil(t, service.collection(session).Load(exp.Equal("_id", grant.OAuthUserTokenID), &saved))
		require.Equal(t, mastodonApp, saved.MastodonAPIClient)
	}
}

// TestCreate_SavesThePKCEChallenge confirms a code grant is saved bound to the challenge its request
// carried, so only the client's verifier redeems it
func TestCreate_SavesThePKCEChallenge(t *testing.T) {

	// BUG-361 pins the consent form's half of this; RFC 7636 Appendix B's verifier and S256 challenge
	const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	const challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"

	service, session := newTestOAuthUserTokenService(t)

	// A public client: no secret, so the challenge is the only thing protecting its code
	client := model.NewOAuthClient()
	client.RedirectURIs = append(client.RedirectURIs, "https://client.example/callback")

	authorization := model.Authorization{UserID: primitive.NewObjectID()}
	request := model.OAuthAuthorizationRequest{
		ResponseType:        "code",
		ClientID:            client.ClientID.Hex(),
		CodeChallenge:       challenge,
		CodeChallengeMethod: model.PKCEMethodS256,
	}

	grant, err := service.Create(session, client, authorization, request)
	require.Nil(t, err)

	// Read the saved record by _id, as TestCreate_CopiesMastodonAPIClient does
	saved := model.NewOAuthUserToken()
	require.Nil(t, service.collection(session).Load(exp.Equal("_id", grant.OAuthUserTokenID), &saved))
	require.True(t, saved.HasPKCEChallenge())
	require.Nil(t, saved.VerifyPKCE(verifier))
	require.NotNil(t, saved.VerifyPKCE(strings.Repeat("x", 43)))

	// A public client's request without a challenge is refused before anything is saved
	request.CodeChallenge = ""
	request.CodeChallengeMethod = ""
	_, err = service.Create(session, client, authorization, request)
	require.NotNil(t, err)
}

// TestCreate_SavesTheRedirectURI confirms a grant records the redirect_uri its code was issued to, including
// the default a registered client's request left out
func TestCreate_SavesTheRedirectURI(t *testing.T) {

	service, session := newTestOAuthUserTokenService(t)

	client := model.NewOAuthClient()
	client.ClientSecret = "secret"
	client.RedirectURIs = append(client.RedirectURIs, "https://client.example/first", "https://client.example/second")

	authorization := model.Authorization{UserID: primitive.NewObjectID()}

	// create issues a code for the redirect_uri, and reads the saved grant back by _id
	create := func(redirectURI string) model.OAuthUserToken {
		t.Helper()

		request := model.OAuthAuthorizationRequest{ResponseType: "code", ClientID: client.ClientID.Hex(), RedirectURI: redirectURI}
		grant, err := service.Create(session, client, authorization, request)
		require.Nil(t, err)

		saved := model.NewOAuthUserToken()
		require.Nil(t, service.collection(session).Load(exp.Equal("_id", grant.OAuthUserTokenID), &saved))
		return saved
	}

	require.Equal(t, "https://client.example/second", create("https://client.example/second").RedirectURI())
	require.Equal(t, "https://client.example/first", create("").RedirectURI(), "a request with none records the default its code went to")
}

// TestOAuthUserToken_ErrorsCarryNoGrant confirms a failed write names the grant by its ID, and never carries
// the grant, whose PKCE challenge is the verifier itself under the "plain" method
func TestOAuthUserToken_ErrorsCarryNoGrant(t *testing.T) {

	challenge := strings.Repeat("v", 43)

	// newGrant returns an unsaved grant bound to the challenge
	newGrant := func() model.OAuthUserToken {
		grant := newTestGrant(t)
		grant.SetPKCEChallenge(challenge, model.PKCEMethodPlain)
		grant.SetRedirectURI("https://client.example/callback")
		return grant
	}

	t.Run("Save refused by the database", func(t *testing.T) {
		service, session := newTestOAuthUserTokenService(t)
		grant := newGrant()

		err := service.Save(session, &grant, "ERROR: synthetic")
		require.NotNil(t, err)
		require.Equal(t, "service.OAuthUserToken.Save", derp.Location(err))
		requireNoGrantSecrets(t, err, grant, challenge)
	})

	t.Run("Save refused by the schema", func(t *testing.T) {
		service, session := newTestOAuthUserTokenService(t)
		grant := newGrant()
		grant.Scopes = append(grant.Scopes, strings.Repeat("s", 200))

		err := service.Save(session, &grant, "create")
		require.NotNil(t, err)
		require.Equal(t, "service.OAuthUserToken.Save", derp.Location(err))
		requireNoGrantSecrets(t, err, grant, challenge)
	})

	t.Run("Delete", func(t *testing.T) {
		service, session := newTestOAuthUserTokenService(t)
		grant := newGrant()
		require.Nil(t, service.Save(session, &grant, "create"))

		err := service.Delete(session, &grant, "ERROR: synthetic")
		require.NotNil(t, err)
		require.Equal(t, "service.OAuthUserToken.Delete", derp.Location(err))
		requireNoGrantSecrets(t, err, grant, challenge)
	})

	t.Run("Create", func(t *testing.T) {
		service, session := newTestOAuthUserTokenService(t)

		client := model.NewOAuthClient()
		client.RedirectURIs = append(client.RedirectURIs, "https://client.example/callback")

		// A scope longer than the schema allows fails the save after the grant is built
		request := model.OAuthAuthorizationRequest{
			ResponseType:        "code",
			ClientID:            client.ClientID.Hex(),
			Scope:               strings.Repeat("s", 200),
			CodeChallenge:       challenge,
			CodeChallengeMethod: model.PKCEMethodPlain,
		}

		_, err := service.Create(session, client, model.Authorization{UserID: primitive.NewObjectID()}, request)
		require.NotNil(t, err)
		require.Equal(t, "service.OAuthUserToken.Create", derp.Location(err))
		secretcheck.RequireAbsent(t, err, challenge)
	})
}

// TestExchangeCode_MastodonAPIClientTokenHasNoExpiry confirms a Mastodon app's access token carries no
// "exp" claim and still parses as valid, while other grants keep theirs
func TestExchangeCode_MastodonAPIClientTokenHasNoExpiry(t *testing.T) {

	service, _, session := newReplicaSetOAuthUserTokenService(t)

	for _, mastodonApp := range []bool{true, false} {

		grant := newTestGrant(t)
		grant.MastodonAPIClient = mastodonApp
		require.Nil(t, service.Save(session, &grant, "create"))
		require.Nil(t, service.ExchangeCode(session, &grant))

		parsed, err := service.jwtService.ParseString(grant.Token)
		require.Nil(t, err)
		require.True(t, parsed.Valid)

		expiry, err := parsed.Claims.GetExpirationTime()
		require.Nil(t, err)

		if mastodonApp {
			require.Nil(t, expiry, "a Mastodon app's token does not expire")
			continue
		}

		require.NotNil(t, expiry)
		require.WithinDuration(t, time.Now().Add(model.OAuthAccessTokenLifetime), expiry.Time, time.Minute)
	}
}

// TestCreate_ImplicitGrantHasNoCode verifies that a grant whose token was returned directly cannot
// also be redeemed as an authorization code, which would add the refresh token an implicit grant never gets
func TestCreate_ImplicitGrantHasNoCode(t *testing.T) {

	service, session := newTestOAuthUserTokenService(t)

	client := model.NewOAuthClient()
	client.ClientSecret = "secret"
	client.RedirectURIs = append(client.RedirectURIs, "https://client.example/callback")
	client.Scopes = append(client.Scopes, "read")

	authorization := model.Authorization{UserID: primitive.NewObjectID()}
	request := model.OAuthAuthorizationRequest{ResponseType: "token", ClientID: client.ClientID.Hex(), Scope: "read"}

	grant, err := service.Create(session, client, authorization, request)
	require.NoError(t, err)
	require.NotEmpty(t, grant.Token)
	require.True(t, grant.CodeRedeemed)

	// RULE: The grant has no code, so redeeming it is refused and revokes nothing
	require.Empty(t, grant.Code())
	require.Empty(t, grant.CodeHash)
	err = service.ExchangeCode(session, &grant)
	require.True(t, derp.IsBadRequest(err))
	require.Empty(t, grant.RefreshToken)

	saved := model.NewOAuthUserToken()
	require.Nil(t, service.collection(session).Load(exp.Equal("_id", grant.OAuthUserTokenID), &saved))
	require.False(t, saved.IsDeleted(), "an implicit grant is never revoked as a reused code")
}

// TestOAuthUserToken_JWT_NamesThisDomain pins BUG-305: an access token verifies on the domain that
// issued it, and on no other domain that reads the same keys
func TestOAuthUserToken_JWT_NamesThisDomain(t *testing.T) {

	service, _ := newTestOAuthUserTokenService(t)

	token, err := service.JWT(primitive.NewObjectID(), primitive.NewObjectID(), "read", time.Hour)
	require.NoError(t, err)

	_, err = service.jwtService.ParseString(token)
	require.NoError(t, err)

	other := NewJWT(service.jwtService.getDatabase, nil, service.jwtService.getMasterKey, otherJWTHostname, otherDomainID)
	_, err = other.ParseString(token)
	require.Error(t, err)
}

// TestOAuthUserToken_JWT_SignsTokensThatNeverExpireWithTheAPIKey verifies that a token with no expiry is signed
// with the permanent key, which the daily purge keeps, and that any other token uses today's key
func TestOAuthUserToken_JWT_SignsTokensThatNeverExpireWithTheAPIKey(t *testing.T) {

	service, _ := newTestOAuthUserTokenService(t)

	for name, test := range map[string]struct {
		lifetime time.Duration
		keyName  string
	}{
		"NeverExpires": {lifetime: 0, keyName: model.JWTKeyNameAPI},
		"OneHour":      {lifetime: time.Hour, keyName: time.Now().Format(jwtKeyDateFormat)},
	} {
		t.Run(name, func(t *testing.T) {

			token, err := service.JWT(primitive.NewObjectID(), primitive.NewObjectID(), "read", test.lifetime)
			require.NoError(t, err)

			unverified, _, err := jwt.NewParser().ParseUnverified(token, jwt.MapClaims{})
			require.NoError(t, err)
			require.Equal(t, test.keyName, unverified.Header["kid"])

			_, err = service.jwtService.ParseString(token)
			require.NoError(t, err)
		})
	}
}

// TestOAuthUserToken_AppJWT verifies that an app token names its client and nobody else, never expires,
// is signed with the permanent key, and verifies only on the domain that issued it
func TestOAuthUserToken_AppJWT(t *testing.T) {

	service, _ := newTestOAuthUserTokenService(t)
	clientID := primitive.NewObjectID()

	token, err := service.AppJWT(clientID, "read")
	require.NoError(t, err)

	parsed, err := service.jwtService.ParseString(token)
	require.NoError(t, err)
	require.Equal(t, model.JWTKeyNameAPI, parsed.Header["kid"], "the daily purge would strand any other key")

	claims, ok := parsed.Claims.(*model.Authorization)
	require.True(t, ok)
	require.True(t, claims.IsAppToken())
	require.True(t, claims.IsAccessToken())
	require.Equal(t, clientID, claims.ClientID)
	require.Equal(t, []string{"read"}, claims.Scopes())
	require.True(t, claims.UserID.IsZero(), "no User stands behind an app token")
	require.True(t, claims.OAuthUserTokenID.IsZero(), "no grant stands behind an app token")
	require.Empty(t, claims.Subject)
	require.Nil(t, claims.ExpiresAt, "an app token never expires")

	// BUG-305: another domain that reads the same keys refuses the token
	other := NewJWT(service.jwtService.getDatabase, nil, service.jwtService.getMasterKey, otherJWTHostname, otherDomainID)
	_, err = other.ParseString(token)
	require.Error(t, err)
}

// TestOAuthUserToken_AppJWT_Refusals verifies that no token is minted without a client, or without a JWT service
func TestOAuthUserToken_AppJWT_Refusals(t *testing.T) {

	service, _ := newTestOAuthUserTokenService(t)

	token, err := service.AppJWT(primitive.NilObjectID, "read")
	require.Error(t, err)
	require.True(t, derp.IsServerError(err))
	require.Empty(t, token)

	// A service that was never wired returns an error, and does not panic
	unwired := NewOAuthUserToken()
	token, err = unwired.AppJWT(primitive.NewObjectID(), "read")
	require.Error(t, err)
	require.Empty(t, token)
}

/******************************************
 * Untested Paths
 *
 * mintInitialTokens and RefreshGrant cannot fail at
 * NewRefreshSecret, because crypto/rand never
 * returns an error.  JWT cannot fail at
 * SignedString, because GetCurrentKey always
 * returns the []byte key that HS256 signs with.
 ******************************************/

// svcaTokenService returns an OAuthUserToken service on a real MongoDB, with a working JWT service
func svcaTokenService(t *testing.T) (*OAuthUserToken, svcaSession) {

	t.Helper()

	service, _, session := newReplicaSetOAuthUserTokenService(t)
	service.oauthClientService = &OAuthClient{}

	return service, svcaWrap(session)
}

// svcaBrokenJWT returns a JWT service that can neither load nor create a signing key
func svcaBrokenJWT() *JWT {
	jwtService := newTestJWT(svcaServer{})
	return &jwtService
}

// svcaSaveClient stores an OAuth client with the given scopes, and returns it
func svcaSaveClient(t *testing.T, session data.Session, scopes ...string) model.OAuthClient {

	t.Helper()

	client := model.NewOAuthClient()
	client.Name = "Test Client"
	client.Scopes = append(client.Scopes, scopes...)
	require.NoError(t, session.Collection("OAuthClient").Save(&client, "test setup"))

	return client
}

// TestOAuthUserToken_Lifecycle verifies that Refresh takes its services and host from the Factory
func TestOAuthUserToken_Lifecycle(t *testing.T) {

	factory := svcaFactory("social.example")
	service := NewOAuthUserToken()

	service.Refresh(factory)
	service.Close()

	require.Same(t, factory.OAuthClient(), service.oauthClientService)
	require.Same(t, factory.JWT(), service.jwtService)
	require.Equal(t, "https://social.example", service.host)
}

// TestOAuthUserToken_ModelService verifies the generic methods that every model service has
func TestOAuthUserToken_ModelService(t *testing.T) {

	service, session := svcaTokenService(t)

	require.Equal(t, "OAuthUserToken", service.ObjectType())

	// ObjectNew returns a new grant with an ID of its own
	created, ok := service.ObjectNew().(*model.OAuthUserToken)
	require.True(t, ok)
	require.False(t, created.OAuthUserTokenID.IsZero())
	require.Equal(t, created.OAuthUserTokenID, service.ObjectID(created))

	// Any other object has no ID, and is neither saved nor deleted
	wrongType := model.NewUser()
	require.Equal(t, primitive.NilObjectID, service.ObjectID(&wrongType))
	require.Equal(t, primitive.NilObjectID, service.ObjectID(nil))

	err := service.ObjectSave(session, &wrongType, "test")
	require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	require.Equal(t, "service.OAuthUserToken.ObjectSave", derp.Location(err))

	err = service.ObjectDelete(session, &wrongType, "test")
	require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	require.Equal(t, "service.OAuthUserToken.ObjectDelete", derp.Location(err))

	// No one may act on a grant through the generic path
	err = service.ObjectUserCan(created, model.Authorization{DomainOwner: true}, "view")
	require.True(t, derp.IsUnauthorized(err))

	// Save, load, query and delete through the generic path
	created.UserID = primitive.NewObjectID()
	created.ClientID = primitive.NewObjectID()
	created.Scopes = append(created.Scopes, "read")
	require.NoError(t, service.ObjectSave(session, created, "test"))

	loaded, err := service.ObjectLoad(session, exp.Equal("_id", created.OAuthUserTokenID))
	require.NoError(t, err)
	require.Equal(t, created.UserID, loaded.(*model.OAuthUserToken).UserID)

	queried := make([]model.OAuthUserToken, 0)
	require.NoError(t, service.ObjectQuery(session, &queried, exp.Equal("userId", created.UserID)))
	require.Len(t, queried, 1)
	require.Equal(t, created.OAuthUserTokenID, queried[0].OAuthUserTokenID)

	count, err := service.Count(session, exp.Equal("userId", created.UserID))
	require.NoError(t, err)
	require.Equal(t, int64(1), count)

	require.NoError(t, service.ObjectDelete(session, created, "test"))

	// A deleted grant is found by none of them
	missing, err := service.ObjectLoad(session, exp.Equal("_id", created.OAuthUserTokenID))
	require.True(t, derp.IsNotFound(err))
	require.NotNil(t, missing, "a failed load still returns a new grant")

	count, err = service.Count(session, exp.Equal("userId", created.UserID))
	require.NoError(t, err)
	require.Zero(t, count)

	result, err := service.Query(session, exp.Equal("userId", created.UserID))
	require.NoError(t, err)
	require.Empty(t, result)
	require.NotNil(t, result)
}

// TestOAuthUserToken_CustomQueries verifies each lookup against a real MongoDB
func TestOAuthUserToken_CustomQueries(t *testing.T) {

	service, session := svcaTokenService(t)

	grant := newTestGrant(t) // scopes: read write
	require.NoError(t, service.Save(session, &grant, "test"))

	other := newTestGrant(t)
	other.UserID = grant.UserID
	other.Scopes = sliceof.String{"profile"}
	require.NoError(t, service.Save(session, &other, "test"))

	// check defines one lookup that must find the expected grant
	check := func(name string, wantID primitive.ObjectID, load func(*model.OAuthUserToken) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			loaded := model.NewOAuthUserToken()
			require.NoError(t, load(&loaded))
			require.Equal(t, wantID, loaded.OAuthUserTokenID)
		})
	}

	// checkMissing defines one lookup that must find nothing
	checkMissing := func(name string, load func(*model.OAuthUserToken) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			loaded := model.NewOAuthUserToken()
			require.True(t, derp.IsNotFound(load(&loaded)))
		})
	}

	check("LoadByID finds the owner's grant", grant.OAuthUserTokenID, func(loaded *model.OAuthUserToken) error {
		return service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, loaded)
	})

	checkMissing("LoadByID refuses another User", func(loaded *model.OAuthUserToken) error {
		return service.LoadByID(session, primitive.NewObjectID(), grant.OAuthUserTokenID, loaded)
	})

	// BUG: LoadByUserAndScope passes one string to an "in" criteria, and MongoDB refuses "$in" with no array
	t.Run("LoadByUserAndScope fails on MongoDB for every scope", func(t *testing.T) {
		for _, scope := range []string{"profile", "write", "admin", ""} {
			loaded := model.NewOAuthUserToken()
			err := service.LoadByUserAndScope(session, grant.UserID, scope, &loaded)
			require.Error(t, err, "scope %q", scope)
			require.False(t, derp.IsNotFound(err), "scope %q", scope)
			require.Contains(t, derp.RootMessage(err), "$in needs an array")
		}
	})

	check("LoadByClientAndID finds the client's grant", grant.OAuthUserTokenID, func(loaded *model.OAuthUserToken) error {
		return service.LoadByClientAndID(session, grant.OAuthUserTokenID, grant.ClientID, loaded)
	})

	checkMissing("LoadByClientAndID refuses another client", func(loaded *model.OAuthUserToken) error {
		return service.LoadByClientAndID(session, grant.OAuthUserTokenID, other.ClientID, loaded)
	})

	checkMissing("LoadByClientAndID refuses a zero ID", func(loaded *model.OAuthUserToken) error {
		return service.LoadByClientAndID(session, primitive.NilObjectID, primitive.NilObjectID, loaded)
	})
}

// TestOAuthUserToken_DeleteByClient verifies that one client's grants are deleted, and no others
func TestOAuthUserToken_DeleteByClient(t *testing.T) {

	service, session := svcaTokenService(t)
	clientID := primitive.NewObjectID()

	for range 3 {
		grant := newTestGrant(t)
		grant.ClientID = clientID
		require.NoError(t, service.Save(session, &grant, "test"))
	}

	kept := newTestGrant(t)
	require.NoError(t, service.Save(session, &kept, "test"))

	require.NoError(t, service.DeleteByClient(session, clientID, "client removed"))

	remaining, err := service.Query(session, exp.All())
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	require.Equal(t, kept.OAuthUserTokenID, remaining[0].OAuthUserTokenID)

	// The delete is virtual: the records remain, marked deleted
	stored, err := session.Collection("OAuthUserToken").Count(exp.Equal("clientId", clientID))
	require.NoError(t, err)
	require.Equal(t, int64(3), stored)

	// A client with no grants is not an error
	require.NoError(t, service.DeleteByClient(session, primitive.NewObjectID(), "nothing"))

	t.Run("a failed iterator is wrapped", func(t *testing.T) {
		err := service.DeleteMany(svcaMemory(t).fail("OAuthUserToken.Iterator"), exp.All(), "test")
		svcaRequireFault(t, err)
		require.Equal(t, "service.OAuthUserToken.DeleteMany", derp.Location(err))
	})

	t.Run("a failed delete stops the loop", func(t *testing.T) {
		session.fail("OAuthUserToken.Delete")
		defer session.heal()
		err := service.DeleteMany(session, exp.All(), "test")
		svcaRequireFault(t, err)
		require.Equal(t, "service.OAuthUserToken.DeleteMany", derp.Location(err))
		require.Equal(t, "Deleting OAuthUserToken", derp.Message(err))
	})
}

// TestOAuthUserToken_CreateFromUser verifies the grant a server-initiated signup receives
func TestOAuthUserToken_CreateFromUser(t *testing.T) {

	service, session := svcaTokenService(t)
	client := svcaSaveClient(t, session, "read", "write", "push")

	user := model.NewUser()

	// check defines one requested scope string, and the scopes granted for it
	check := func(name string, scope string, want []string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			grant, err := service.CreateFromUser(session, &user, client.ClientID, scope)
			require.NoError(t, err)
			require.Equal(t, want, []string(grant.Scopes))
			require.Equal(t, client.ClientID, grant.ClientID)
			require.Equal(t, user.UserID, grant.UserID)
			require.True(t, grant.APIUser)
			require.True(t, grant.CodeRedeemed, "there is no code to redeem")
			require.Equal(t, 1, grant.Generation)
			require.NotEmpty(t, grant.Token)

			// The refresh token names this grant, and its hash is what was stored
			grantID, generation, secret, err := model.ParseRefreshToken(grant.RefreshToken)
			require.NoError(t, err)
			require.Equal(t, grant.OAuthUserTokenID, grantID)
			require.Equal(t, 1, generation)
			require.NotEmpty(t, secret)

			stored := model.NewOAuthUserToken()
			require.NoError(t, service.LoadByID(session, user.UserID, grant.OAuthUserTokenID, &stored))
			require.Equal(t, grant.RefreshHash, stored.RefreshHash)
			require.NotEmpty(t, stored.RefreshHash)
			require.Empty(t, stored.Token, "the access token is never stored")
			require.Empty(t, stored.RefreshToken, "the refresh token is never stored")
		})
	}

	check("no scope falls back to all of the client's scopes", "", []string{"read", "write", "push"})
	check("only separators fall back to the client's scopes", " , ,  ", []string{"read", "write", "push"})
	check("spaces separate scopes", "read write", []string{"read", "write"})
	check("commas separate scopes", "read,push", []string{"read", "push"})
	check("a repeated scope is kept once", "read read", []string{"read"})

	// This looks wrong: a scope the client never registered is granted as asked
	check("a scope outside the client's own is granted", "admin:write", []string{"admin:write"})

	t.Run("an unknown client is refused", func(t *testing.T) {
		grant, err := service.CreateFromUser(session, &user, primitive.NewObjectID(), "read")
		require.True(t, derp.IsNotFound(err))
		require.Equal(t, "service.OAuthUserToken.CreateFromUser", derp.Location(err))
		require.Equal(t, model.OAuthUserToken{}, grant)
	})

	t.Run("a scope the schema refuses fails the save", func(t *testing.T) {
		grant, err := service.CreateFromUser(session, &user, client.ClientID, strings.Repeat("s", 200))
		require.Error(t, err)
		require.Equal(t, "service.OAuthUserToken.CreateFromUser", derp.Location(err))
		require.Equal(t, "Saving grant", derp.Message(err))
		require.Equal(t, model.OAuthUserToken{}, grant)
	})

	t.Run("a signing key that cannot be made is an error", func(t *testing.T) {
		broken := *service
		broken.jwtService = svcaBrokenJWT()
		grant, err := broken.CreateFromUser(session, &user, client.ClientID, "read")
		svcaRequireFault(t, err)
		require.Equal(t, "Minting tokens", derp.Message(err))
		require.Equal(t, model.OAuthUserToken{}, grant)
	})
}

// TestNarrowScopes verifies that a refresh may ask for a subset of its scopes, and nothing more
func TestNarrowScopes(t *testing.T) {

	granted := sliceof.String{"read", "write", "push"}

	// check defines one request that is allowed, and the scopes it is issued
	check := func(name string, requested string, want sliceof.String) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			got, err := narrowScopes(granted, requested)
			require.NoError(t, err)
			require.Equal(t, want, got)
		})
	}

	// checkErr defines one request that is refused
	checkErr := func(name string, granted sliceof.String, requested string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			got, err := narrowScopes(granted, requested)
			require.True(t, derp.IsBadRequest(err))
			require.Nil(t, got)
		})
	}

	check("an empty request keeps every scope", "", granted)
	check("a request of only separators keeps every scope", " , ", granted)
	check("one scope narrows to it", "write", sliceof.String{"write"})
	check("the request's order is kept", "push read", sliceof.String{"push", "read"})
	check("a repeated scope is issued once", "read,read", sliceof.String{"read"})
	check("the whole set may be asked for", "read write push", granted)

	checkErr("a scope outside the grant is refused", granted, "read admin")
	checkErr("a scope in another case is refused", granted, "READ")
	checkErr("a prefix of a scope is refused", granted, "rea")
	checkErr("a grant with no scopes refuses every request", sliceof.NewString(), "read")
	checkErr("a nil grant refuses every request", nil, "read")
}

// TestOAuthUserToken_Create_Refusals verifies the requests that Create refuses before it stores anything
func TestOAuthUserToken_Create_Refusals(t *testing.T) {

	service, session := svcaTokenService(t)

	client := model.NewOAuthClient()
	client.ClientSecret = "secret"
	client.RedirectURIs = append(client.RedirectURIs, "https://client.example/callback")
	client.Scopes = append(client.Scopes, "read")

	signedIn := model.Authorization{UserID: primitive.NewObjectID()}
	request := model.OAuthAuthorizationRequest{ResponseType: "token", ClientID: client.ClientID.Hex(), Scope: "read"}

	t.Run("a visitor who is not signed in is refused", func(t *testing.T) {
		grant, err := service.Create(session, client, model.Authorization{}, request)
		require.True(t, derp.IsUnauthorized(err))
		require.Equal(t, model.OAuthUserToken{}, grant)
	})

	t.Run("a request the client does not allow is refused", func(t *testing.T) {
		bad := request
		bad.Scope = "admin"
		grant, err := service.Create(session, client, signedIn, bad)
		require.Error(t, err)
		require.Equal(t, "service.OAuthUserToken.Create", derp.Location(err))
		require.Equal(t, model.OAuthUserToken{}, grant)
	})

	t.Run("an implicit grant with no signing key is refused", func(t *testing.T) {
		broken := *service
		broken.jwtService = svcaBrokenJWT()
		grant, err := broken.Create(session, client, signedIn, request)
		svcaRequireFault(t, err)
		require.Equal(t, "Generating access token", derp.Message(err))
		require.Equal(t, model.OAuthUserToken{}, grant)
	})

	// None of the refusals stored a grant
	count, err := service.Count(session, exp.All())
	require.NoError(t, err)
	require.Zero(t, count)
}

// TestExchangeCode_Failures verifies that a mint or save failure after the redemption is a server error
func TestExchangeCode_Failures(t *testing.T) {

	t.Run("a signing key that cannot be made is a server error", func(t *testing.T) {
		service, session := svcaTokenService(t)
		grant := persistTestGrant(t, service, session)

		service.jwtService = svcaBrokenJWT()
		err := service.ExchangeCode(session, &grant)

		svcaRequireFault(t, err)
		require.Equal(t, "Minting tokens", derp.Message(err))
		require.Empty(t, grant.Token)
		require.Empty(t, grant.RefreshToken)

		// Outside a transaction the code stays spent, although nothing was issued
		require.True(t, grant.CodeRedeemed)
	})

	t.Run("a grant the schema refuses is a server error", func(t *testing.T) {
		service, session := svcaTokenService(t)

		// The grant is stored without validation, as a record written before the schema tightened would be
		grant := newTestGrant(t)
		grant.Scopes = sliceof.String{strings.Repeat("s", 200)}
		require.NoError(t, session.Collection("OAuthUserToken").Save(&grant, "test setup"))

		err := service.ExchangeCode(session, &grant)
		require.Error(t, err)
		require.Equal(t, "service.OAuthUserToken.ExchangeCode", derp.Location(err))
		require.Equal(t, "Saving grant", derp.Message(err))
	})

	t.Run("a session that is not MongoDB cannot redeem a code", func(t *testing.T) {
		service, session := newTestOAuthUserTokenService(t)
		grant := persistTestGrant(t, service, session)

		err := service.ExchangeCode(session, &grant)
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.False(t, grant.CodeRedeemed)
	})
}

// TestRefreshGrant_Failures verifies each database and signing failure of a refresh
func TestRefreshGrant_Failures(t *testing.T) {

	// issued returns a service, a session, a grant holding its first tokens, and its refresh secret
	issued := func(t *testing.T) (*OAuthUserToken, svcaSession, model.OAuthUserToken, string) {
		t.Helper()
		service, session := svcaTokenService(t)
		grant := persistTestGrant(t, service, session)
		issueTestTokens(t, service, session, &grant)
		_, _, secret, err := model.ParseRefreshToken(grant.RefreshToken)
		require.NoError(t, err)
		return service, session, grant, secret
	}

	t.Run("a wrong generation is refused and nothing is saved", func(t *testing.T) {
		service, session, grant, secret := issued(t)
		err := service.RefreshGrant(session.fail("OAuthUserToken.Save", "OAuthUserToken.Delete"), &grant, 7, secret, "")
		require.True(t, derp.IsBadRequest(err))
		require.Equal(t, "Invalid refresh_token", derp.Message(err))
		require.Equal(t, 1, grant.Generation)
	})

	t.Run("an empty secret is refused", func(t *testing.T) {
		service, session, grant, _ := issued(t)
		err := service.RefreshGrant(session, &grant, 1, "", "")
		require.True(t, derp.IsBadRequest(err))
	})

	t.Run("a negative generation is refused", func(t *testing.T) {
		service, session, grant, secret := issued(t)
		err := service.RefreshGrant(session, &grant, -1, secret, "")
		require.True(t, derp.IsBadRequest(err))
	})

	t.Run("reuse is forbidden, and the grant is deleted", func(t *testing.T) {
		service, session, grant, secret := issued(t)
		require.NoError(t, service.RefreshGrant(session, &grant, 1, secret, ""))
		grant.RotatedAt = time.Now().Add(-model.OAuthRefreshGracePeriod - time.Minute).Unix()

		err := service.RefreshGrant(session, &grant, 1, secret, "")
		require.True(t, derp.IsForbidden(err))

		reloaded := model.NewOAuthUserToken()
		require.True(t, derp.IsNotFound(service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, &reloaded)))
	})

	t.Run("reuse whose delete fails reports the delete", func(t *testing.T) {
		service, session, grant, secret := issued(t)
		require.NoError(t, service.RefreshGrant(session, &grant, 1, secret, ""))
		grant.RotatedAt = time.Now().Add(-model.OAuthRefreshGracePeriod - time.Minute).Unix()

		err := service.RefreshGrant(session.fail("OAuthUserToken.Delete"), &grant, 1, secret, "")
		svcaRequireFault(t, err)
		require.Equal(t, "Revoking grant after reuse", derp.Message(err))
		require.False(t, derp.IsForbidden(err))
	})

	t.Run("a wider scope is refused before the secret rotates", func(t *testing.T) {
		service, session, grant, secret := issued(t)
		err := service.RefreshGrant(session, &grant, 1, secret, "read admin")
		require.True(t, derp.IsBadRequest(err))
		require.Equal(t, "Invalid scope", derp.Message(err))
		require.Equal(t, 1, grant.Generation)

		// The same secret still works
		require.NoError(t, service.RefreshGrant(session, &grant, 1, secret, "read"))
	})

	t.Run("a failed save reports the save, after the copy in memory has rotated", func(t *testing.T) {
		service, session, grant, secret := issued(t)
		err := service.RefreshGrant(session.fail("OAuthUserToken.Save"), &grant, 1, secret, "")
		svcaRequireFault(t, err)
		require.Equal(t, "Saving grant", derp.Message(err))
		require.Equal(t, 2, grant.Generation)

		// The stored grant is still at generation 1
		session.heal()
		stored := model.NewOAuthUserToken()
		require.NoError(t, service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, &stored))
		require.Equal(t, 1, stored.Generation)
	})

	t.Run("a failed signature is reported after the rotation is stored", func(t *testing.T) {
		service, session, grant, secret := issued(t)
		oldToken := grant.RefreshToken
		service.jwtService = svcaBrokenJWT()

		err := service.RefreshGrant(session, &grant, 1, secret, "read")
		svcaRequireFault(t, err)
		require.Equal(t, "Generating access token", derp.Message(err))
		require.Equal(t, oldToken, grant.RefreshToken, "no new refresh token is handed out")
		require.Equal(t, sliceof.String{"read", "write"}, grant.Scopes)

		// This looks wrong: the stored secret rotated, and the client was never given the new one
		stored := model.NewOAuthUserToken()
		require.NoError(t, service.LoadByID(session, grant.UserID, grant.OAuthUserTokenID, &stored))
		require.Equal(t, 2, stored.Generation)
	})
}

// TestOAuthUserToken_JWT verifies the claims and header of an access token
func TestOAuthUserToken_JWT(t *testing.T) {

	service, _ := newTestOAuthUserTokenService(t)
	grantID := primitive.NewObjectID()
	userID := primitive.NewObjectID()

	// parse returns the verified claims and key name of an access token
	parse := func(t *testing.T, token string) (jwt.MapClaims, string) {
		t.Helper()
		claims := jwt.MapClaims{}
		parsed, err := jwt.ParseWithClaims(token, claims, service.jwtService.FindKey, jwt.WithValidMethods([]string{"HS256"}))
		require.NoError(t, err)
		require.True(t, parsed.Valid)
		return claims, parsed.Header["kid"].(string)
	}

	t.Run("a token with a lifetime expires then", func(t *testing.T) {
		before := time.Now().Unix()
		token, err := service.JWT(grantID, userID, "read write", time.Hour)
		require.NoError(t, err)

		claims, keyName := parse(t, token)
		require.Equal(t, time.Now().Format("20060102"), keyName)
		require.Equal(t, true, claims["A"])
		require.Equal(t, userID.Hex(), claims["U"])
		require.Equal(t, grantID.Hex(), claims["K"])
		require.Equal(t, "read write", claims["S"])
		require.Equal(t, userID.Hex(), claims["sub"])

		issuedAt, err := claims.GetIssuedAt()
		require.NoError(t, err)
		expiresAt, err := claims.GetExpirationTime()
		require.NoError(t, err)
		require.GreaterOrEqual(t, issuedAt.Unix(), before)
		require.Equal(t, issuedAt.Unix()+3600, expiresAt.Unix())
	})

	t.Run("a lifetime of zero never expires", func(t *testing.T) {
		token, err := service.JWT(grantID, userID, "", 0)
		require.NoError(t, err)
		claims, _ := parse(t, token)
		require.NotContains(t, claims, "exp")
		require.Equal(t, "", claims["S"])
	})

	t.Run("a negative lifetime never expires", func(t *testing.T) {
		// This looks wrong: a negative lifetime reads as "no expiry", not "already expired"
		token, err := service.JWT(grantID, userID, "read", -time.Hour)
		require.NoError(t, err)
		claims, _ := parse(t, token)
		require.NotContains(t, claims, "exp")
	})

	t.Run("zero IDs are signed as they are", func(t *testing.T) {
		token, err := service.JWT(primitive.NilObjectID, primitive.NilObjectID, "read", time.Minute)
		require.NoError(t, err)
		claims, _ := parse(t, token)
		require.Equal(t, primitive.NilObjectID.Hex(), claims["sub"])
	})

	t.Run("a signing key that cannot be made is an error", func(t *testing.T) {
		broken := *service
		broken.jwtService = svcaBrokenJWT()
		token, err := broken.JWT(grantID, userID, "read", time.Hour)
		svcaRequireFault(t, err)
		require.Equal(t, "service.OAuthUserToken.JWT", derp.Location(err))
		require.Empty(t, token)
	})
}

// TestOAuthUserToken_DatabaseErrors verifies that the plain reads return a failed call as it is
func TestOAuthUserToken_DatabaseErrors(t *testing.T) {

	service := NewOAuthUserToken()

	_, err := service.Count(svcaMemory(t).fail("OAuthUserToken.Count"), exp.All())
	svcaRequireFault(t, err)

	result, err := service.Query(svcaMemory(t).fail("OAuthUserToken.Query"), exp.All())
	svcaRequireFault(t, err)
	require.Empty(t, result)

	err = service.ObjectQuery(svcaMemory(t).fail("OAuthUserToken.Query"), &result, exp.All())
	svcaRequireFault(t, err)

	_, err = service.ObjectLoad(svcaMemory(t).fail("OAuthUserToken.Load"), exp.All())
	svcaRequireFault(t, err)
	require.Equal(t, "service.OAuthUserToken", derp.Location(err))
}

// FuzzNarrowScopes verifies that an issued scope set is never wider than the grant
func FuzzNarrowScopes(f *testing.F) {

	for _, seed := range []string{"", "read", "read write", "read,admin", " , ", "READ", "read read", "\xff", "re ad"} {
		f.Add(seed, "read write push")
	}

	f.Fuzz(func(t *testing.T, requested string, grantedText string) {

		granted := sliceof.String(model.ParseOAuthScopes(grantedText))
		issued, err := narrowScopes(granted, requested)

		// A refusal issues nothing
		if err != nil {
			require.Nil(t, issued)
			return
		}

		for _, scope := range issued {
			require.Contains(t, granted, scope)
		}

		// Narrowing twice changes nothing
		again, err := narrowScopes(granted, strings.Join(issued, " "))
		require.NoError(t, err)
		require.ElementsMatch(t, issued, again)
	})
}
