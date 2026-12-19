package mastodon

import (
	"errors"
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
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
