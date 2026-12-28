package mastodon

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestRequireGrant confirms a live grant passes, a missing or absent grant is a 401, and a database
// error is not mistaken for a revoke
func TestRequireGrant(t *testing.T) {

	userID := primitive.NewObjectID()
	grantID := primitive.NewObjectID()
	authorization := model.Authorization{UserID: userID, OAuthUserTokenID: grantID}

	var askedUser, askedGrant primitive.ObjectID

	found := func(user primitive.ObjectID, grant primitive.ObjectID) error {
		askedUser, askedGrant = user, grant
		return nil
	}

	require.NoError(t, requireGrant(authorization, found))
	require.Equal(t, userID, askedUser, "the grant is loaded for the token's own User")
	require.Equal(t, grantID, askedGrant)

	revoked := func(primitive.ObjectID, primitive.ObjectID) error {
		return derp.NotFound("test", "OAuthUserToken not found")
	}

	err := requireGrant(authorization, revoked)
	require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err), "a disconnected app is signed out")
	require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(derp.Wrap(err, "test", "Checking OAuth grant")), "wrapping keeps the 401")

	err = requireGrant(model.Authorization{UserID: userID}, found)
	require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err), "a token with no grant is refused")

	askedGrant = primitive.NilObjectID
	err = requireGrant(model.Authorization{OAuthUserTokenID: grantID}, found)
	require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err), "a grant that names no User is refused")
	require.True(t, askedGrant.IsZero(), "the refusal costs no query")

	err = requireGrant(model.Authorization{IdentityID: primitive.NewObjectID(), OAuthUserTokenID: grantID}, found)
	require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err), "an Identity with a grant but no User is refused")

	broken := func(primitive.ObjectID, primitive.ObjectID) error {
		return derp.Internal("test", "Database is unavailable", errors.New("connection refused"))
	}

	err = requireGrant(authorization, broken)
	require.Error(t, err)
	require.NotEqual(t, http.StatusUnauthorized, derp.ErrorCode(err), "a database error does not sign the app out")
}

// TestRequireGrant_Details covers the messages, the wrapped cause, and a zero User ID
func TestRequireGrant_Details(t *testing.T) {

	grantID := primitive.NewObjectID()

	t.Run("a token with no grant is refused without loading anything", func(t *testing.T) {

		loader := func(primitive.ObjectID, primitive.ObjectID) error {
			t.Fatal("no grant should be loaded")
			return nil
		}

		err := requireGrant(model.Authorization{UserID: primitive.NewObjectID()}, loader)
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
		require.Equal(t, "Bearer token is not an OAuth grant", derp.Message(err))
	})

	t.Run("a revoked grant names the grant in the error", func(t *testing.T) {

		loader := func(primitive.ObjectID, primitive.ObjectID) error { return derp.NotFound("test", "gone") }
		err := requireGrant(model.Authorization{UserID: primitive.NewObjectID(), OAuthUserTokenID: grantID}, loader)

		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
		require.Equal(t, "OAuth grant has been revoked", derp.Message(err))
		require.Contains(t, derp.Details(err), grantID.Hex())
	})

	t.Run("a database error keeps its own code and cause", func(t *testing.T) {

		cause := errors.New("connection refused")
		loader := func(primitive.ObjectID, primitive.ObjectID) error { return cause }
		err := requireGrant(model.Authorization{UserID: primitive.NewObjectID(), OAuthUserTokenID: grantID}, loader)

		require.ErrorIs(t, err, cause)
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Loading OAuth grant", derp.Message(err))
	})

	t.Run("a forbidden grant is not a revoke", func(t *testing.T) {
		loader := func(primitive.ObjectID, primitive.ObjectID) error { return derp.Forbidden("test", "no") }
		err := requireGrant(model.Authorization{UserID: primitive.NewObjectID(), OAuthUserTokenID: grantID}, loader)
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
	})

	t.Run("a token with a grant and no User is refused without loading anything", func(t *testing.T) {

		loader := func(primitive.ObjectID, primitive.ObjectID) error {
			t.Fatal("no grant should be loaded")
			return nil
		}

		err := requireGrant(model.Authorization{OAuthUserTokenID: grantID}, loader)
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
		require.Equal(t, "Bearer token names no User", derp.Message(err))
	})
}

// m2Grant saves an OAuth grant for a User and returns a signed access token issued from it
func m2Grant(t *testing.T, live m2Live, claims model.Authorization) (model.OAuthUserToken, string) {

	t.Helper()

	grant := model.NewOAuthUserToken()
	grant.UserID = claims.UserID
	grant.ClientID = primitive.NewObjectID()
	require.NoError(t, live.factory.OAuthUserToken().Save(live.m2Session(t), &grant, "test"))

	claims.OAuthUserTokenID = grant.OAuthUserTokenID
	token, err := live.factory.JWT().NewToken(&claims)
	require.NoError(t, err)

	return grant, token
}

// m2BearerRequest builds a request to a host, with the given Authorization header
func m2BearerRequest(host string, header string) *http.Request {

	request := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/verify_credentials", nil)
	request.Host = host

	if header != "" {
		request.Header.Set("Authorization", header)
	}

	return request
}

// TestAuthorizer_Live reads bearer tokens against a real domain's signing keys and grants
func TestAuthorizer_Live(t *testing.T) {

	live := m2NewLive(t)
	authorizer := Authorizer(live.server)

	userID := primitive.NewObjectID()
	clientID := primitive.NewObjectID()
	grant, token := m2Grant(t, live, model.Authorization{UserID: userID, ClientID: clientID, Scope: "read write", APIUser: true})

	checkRefused := func(name string, request *http.Request, code int, message string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			authorization, err := authorizer(request)
			require.Equal(t, model.Authorization{}, authorization)
			require.Equal(t, code, derp.ErrorCode(err))
			require.Equal(t, message, derp.Message(err))
		})
	}

	t.Run("a token issued from a live grant returns the claims inside it", func(t *testing.T) {

		authorization, err := authorizer(m2BearerRequest(live.host, "Bearer "+token))

		require.NoError(t, err)
		require.Equal(t, userID, authorization.UserID)
		require.Equal(t, clientID, authorization.ClientID)
		require.Equal(t, "read write", authorization.Scope)
		require.True(t, authorization.APIUser)
		require.False(t, authorization.DomainOwner)
		require.Equal(t, grant.OAuthUserTokenID, authorization.OAuthUserTokenID)
	})

	t.Run("the token is accepted without the word Bearer", func(t *testing.T) {
		authorization, err := authorizer(m2BearerRequest(live.host, token))
		require.NoError(t, err)
		require.Equal(t, userID, authorization.UserID)
	})

	t.Run("the hostname is matched without its case, port, or leading www", func(t *testing.T) {
		authorization, err := authorizer(m2BearerRequest("WWW."+strings.ToUpper(live.host)+":443", "Bearer "+token))
		require.NoError(t, err)
		require.Equal(t, userID, authorization.UserID)
	})

	checkRefused("a host this server does not serve is a 421, whatever the token", m2BearerRequest("not-served.example", "Bearer "+token), http.StatusMisdirectedRequest, "Unrecognized Domain")
	checkRefused("no Authorization header", m2BearerRequest(live.host, ""), http.StatusUnauthorized, "Invalid bearer token")
	checkRefused("only the word Bearer", m2BearerRequest(live.host, "Bearer "), http.StatusUnauthorized, "Invalid bearer token")
	checkRefused("a token that is not a JWT", m2BearerRequest(live.host, "Bearer not.a.token"), http.StatusUnauthorized, "Invalid bearer token")
	checkRefused("a lower case bearer prefix", m2BearerRequest(live.host, "bearer "+token), http.StatusUnauthorized, "Invalid bearer token")
	checkRefused("two spaces after Bearer", m2BearerRequest(live.host, "Bearer  "+token), http.StatusUnauthorized, "Invalid bearer token")
	checkRefused("a Basic header", m2BearerRequest(live.host, "Basic dXNlcjpwYXNz"), http.StatusUnauthorized, "Invalid bearer token")
	checkRefused("a token with its signature cut off", m2BearerRequest(live.host, "Bearer "+token[:strings.LastIndex(token, ".")+1]), http.StatusUnauthorized, "Invalid bearer token")
	checkRefused("a token with one character of its signature changed", m2BearerRequest(live.host, "Bearer "+token[:len(token)-2]+"AA"), http.StatusUnauthorized, "Invalid bearer token")
	checkRefused("invalid UTF-8", m2BearerRequest(live.host, "Bearer \xff\xfe"), http.StatusUnauthorized, "Invalid bearer token")

	t.Run("an unsigned token that claims the same User is refused", func(t *testing.T) {

		claims := model.Authorization{UserID: userID, OAuthUserTokenID: grant.OAuthUserTokenID, DomainOwner: true}
		unsigned, err := jwt.NewWithClaims(jwt.SigningMethodNone, &claims).SignedString(jwt.UnsafeAllowNoneSignatureType)
		require.NoError(t, err)

		_, err = authorizer(m2BearerRequest(live.host, "Bearer "+unsigned))
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
	})

	t.Run("a token signed with a key this server never issued is refused", func(t *testing.T) {

		claims := model.Authorization{UserID: userID, OAuthUserTokenID: grant.OAuthUserTokenID}
		forged := jwt.NewWithClaims(jwt.SigningMethodHS512, &claims)
		forged.Header["kid"] = "no-such-key"
		signed, err := forged.SignedString([]byte("attacker-chosen-secret"))
		require.NoError(t, err)

		_, err = authorizer(m2BearerRequest(live.host, "Bearer "+signed))
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
	})

	t.Run("an expired token is a 401", func(t *testing.T) {

		claims := model.Authorization{UserID: userID, OAuthUserTokenID: grant.OAuthUserTokenID}
		claims.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
		expired, err := live.factory.JWT().NewToken(&claims)
		require.NoError(t, err)

		_, err = authorizer(m2BearerRequest(live.host, "Bearer "+expired))
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
		require.Equal(t, "Invalid bearer token", derp.Message(err))
	})

	t.Run("a session token with no grant is refused", func(t *testing.T) {

		claims := model.Authorization{UserID: userID, DomainOwner: true}
		session, err := live.factory.JWT().NewToken(&claims)
		require.NoError(t, err)

		authorization, err := authorizer(m2BearerRequest(live.host, "Bearer "+session))
		require.Equal(t, model.Authorization{}, authorization)
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
		require.Equal(t, "Checking OAuth grant", derp.Message(err))
	})

	t.Run("a token that names another User's grant is refused", func(t *testing.T) {

		claims := model.Authorization{UserID: primitive.NewObjectID(), OAuthUserTokenID: grant.OAuthUserTokenID}
		borrowed, err := live.factory.JWT().NewToken(&claims)
		require.NoError(t, err)

		_, err = authorizer(m2BearerRequest(live.host, "Bearer "+borrowed))
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
	})

	t.Run("the grant loader finds a User's own grant and no one else's", func(t *testing.T) {

		loadGrant := grantLoader(live.factory)

		require.NoError(t, loadGrant(userID, grant.OAuthUserTokenID))
		require.True(t, derp.IsNotFound(loadGrant(primitive.NewObjectID(), grant.OAuthUserTokenID)))
		require.True(t, derp.IsNotFound(loadGrant(userID, primitive.NewObjectID())))
		require.True(t, derp.IsNotFound(loadGrant(primitive.NilObjectID, primitive.NilObjectID)))
	})

	t.Run("deleting the grant signs the app out at once", func(t *testing.T) {

		revoked, revokedToken := m2Grant(t, live, model.Authorization{UserID: userID})

		_, err := authorizer(m2BearerRequest(live.host, "Bearer "+revokedToken))
		require.NoError(t, err)

		require.NoError(t, live.factory.OAuthUserToken().Delete(live.m2Session(t), &revoked, "test"))

		authorization, err := authorizer(m2BearerRequest(live.host, "Bearer "+revokedToken))
		require.Equal(t, model.Authorization{}, authorization)
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
		require.Equal(t, "Checking OAuth grant", derp.Message(err))
	})

	// Two branches of Authorizer cannot run: jwt.ParseWithClaims returns an error for every token it
	// marks invalid, and JWT.ParseString always parses into *model.Authorization. The "Creating
	// session" branch of grantLoader cannot run either, because service.Factory.Session never fails.
}

// TestAuthorizer_DatabaseFailure confirms a lost domain database is not mistaken for a revoked grant
func TestAuthorizer_DatabaseFailure(t *testing.T) {

	live := m2NewLive(t)

	// Sign a token first, because the signing keys live in the database that is about to be lost
	claims := model.Authorization{UserID: primitive.NewObjectID(), OAuthUserTokenID: primitive.NewObjectID()}
	token, err := live.factory.JWT().NewToken(&claims)
	require.NoError(t, err)

	live.m2Disconnect(t)

	authorization, err := Authorizer(live.server)(m2BearerRequest(live.host, "Bearer "+token))

	require.Equal(t, model.Authorization{}, authorization)
	require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err), "the app is not signed out")
	require.Equal(t, "Checking OAuth grant", derp.Message(err))
}

// FuzzAuthorizer_Header confirms no Authorization header is accepted unless it is a token this server signed
func FuzzAuthorizer_Header(f *testing.F) {

	// The fuzz target needs a live domain, so it is skipped where no replica set answers
	for _, seed := range []string{"", "Bearer ", "Bearer not.a.token", "bearer x", "Basic dXNlcjpwYXNz", "Bearer a.b.c", "Bearer eyJhbGciOiJub25lIn0.e30.", "\xff\xfe", "Bearer \x00"} {
		f.Add(seed)
	}

	var live m2Live
	var once sync.Once

	f.Fuzz(func(t *testing.T, header string) {

		// One domain serves every input. Later inputs need only its hostname and signing keys,
		// which outlive the cleanup that follows the first input.
		once.Do(func() { live = m2NewLive(t) })

		if live.server == nil {
			t.Skip("no live domain")
		}

		// A header with a line break cannot be sent at all
		if strings.ContainsAny(header, "\r\n") {
			return
		}

		authorization, err := Authorizer(live.server)(m2BearerRequest(live.host, header))

		require.Error(t, err)
		require.Equal(t, model.Authorization{}, authorization)
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err))
	})
}

// TestRequireApp confirms an app token passes only on "verify app credentials" while its client exists,
// and that a database error is not mistaken for a deleted client
func TestRequireApp(t *testing.T) {

	clientID := primitive.NewObjectID()
	authorization := model.Authorization{APIUser: true, ClientID: clientID, Scope: "read"}

	var asked []primitive.ObjectID

	found := func(client primitive.ObjectID) error {
		asked = append(asked, client)
		return nil
	}

	require.NoError(t, requireApp(authorization, "/api/v1/apps/verify_credentials", found))
	require.Equal(t, []primitive.ObjectID{clientID}, asked, "the token's own client is loaded")

	// Every other route is refused before any query, whatever its scope
	for _, path := range []string{
		"",
		"/",
		"/api/v1/apps",
		"/api/v1/apps/verify_credentials/",
		"/api/v1/apps/verify_credentials/extra",
		"/API/V1/APPS/VERIFY_CREDENTIALS",
		"/api/v1/apps/verify_credentials%2F",
		"/api/v1/accounts/verify_credentials",
		"/api/v1/accounts/" + clientID.Hex() + "/followers",
		"/api/v1/timelines/home",
		"/api/v1/statuses",
	} {
		asked = nil
		err := requireApp(authorization, path, found)
		require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err), path)
		require.Empty(t, asked, "a refused route costs no query: %s", path)
	}

	deleted := func(primitive.ObjectID) error {
		return derp.NotFound("test", "OAuthClient not found")
	}

	err := requireApp(authorization, "/api/v1/apps/verify_credentials", deleted)
	require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(err), "a deleted app's tokens stop working")
	require.Equal(t, http.StatusUnauthorized, derp.ErrorCode(derp.Wrap(err, "test", "Checking app token")), "wrapping keeps the 401")

	broken := func(primitive.ObjectID) error {
		return derp.Internal("test", "Database is unavailable", errors.New("connection refused"))
	}

	err = requireApp(authorization, "/api/v1/apps/verify_credentials", broken)
	require.Error(t, err)
	require.NotEqual(t, http.StatusUnauthorized, derp.ErrorCode(err), "a database error does not retire the app's tokens")
}
