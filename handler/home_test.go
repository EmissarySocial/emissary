package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/steranko"
	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// testHomeDomain returns a live Domain that names a different home page for each kind of visitor
func testHomeDomain() model.Domain {
	domain := model.NewDomain()
	domain.StateID = model.DomainStateLive
	domain.DefaultAnonymous = "/home"
	domain.DefaultAuthenticated = "/@me/newsfeed"
	domain.DefaultOwner = "/@me"
	return domain
}

// testHomeSessions returns a steranko instance that signs and reads sessions with the fixed test key
func testHomeSessions() *steranko.Steranko {
	return steranko.New(indieAuthSessionUsers{}, indieAuthSessionKeys{})
}

// testHomeSession returns a session cookie value for the provided Authorization, signed with the test key
func testHomeSession(t *testing.T, authorization model.Authorization) string {

	t.Helper()

	authorization.Revalidate = time.Now().Unix()
	token, err := testHomeSessions().CreateJWT(&authorization)
	require.NoError(t, err)

	return token
}

// testHomeRequest returns a steranko context for "GET /" that sends the provided session cookie, if any
func testHomeRequest(cookie string) (*steranko.Context, *httptest.ResponseRecorder) {

	request := httptest.NewRequest(http.MethodGet, "/", nil)

	if cookie != "" {
		request.AddCookie(&http.Cookie{Name: "Authorization", Value: cookie})
	}

	recorder := httptest.NewRecorder()
	return testHomeSessions().Context(echo.New().NewContext(request, recorder)), recorder
}

// testHomeOwner returns the Authorization of a signed-in domain owner
func testHomeOwner() model.Authorization {
	authorization := model.NewAuthorization()
	authorization.UserID = primitive.NewObjectID()
	authorization.DomainOwner = true
	return authorization
}

// testHomeMember returns the Authorization of a signed-in User who does not own the domain
func testHomeMember() model.Authorization {
	authorization := model.NewAuthorization()
	authorization.UserID = primitive.NewObjectID()
	return authorization
}

// TestHomePage verifies that each kind of visitor gets the home page the Domain names for them (BUG-006083)
func TestHomePage(t *testing.T) {

	domain := testHomeDomain()

	test := func(description string, cookie string, expected string) {
		ctx, _ := testHomeRequest(cookie)
		require.Equal(t, expected, homePage(ctx, &domain), description)
	}

	// A session signed with any other key must read as signed out
	forgedOwner := testHomeOwner()
	forged, err := jwt.NewWithClaims(jwt.SigningMethodHS256, &forgedOwner).SignedString([]byte("some-other-key-some-other-key-some-other-key"))
	require.NoError(t, err)

	// A guest Identity and an owner flag without a User are not signed-in Users
	guest := model.NewAuthorization()
	guest.IdentityID = primitive.NewObjectID()

	ownerWithoutUser := model.NewAuthorization()
	ownerWithoutUser.DomainOwner = true

	test("signed out", "", "/home")
	test("domain owner", testHomeSession(t, testHomeOwner()), "/@me")
	test("member", testHomeSession(t, testHomeMember()), "/@me/newsfeed")
	test("guest identity", testHomeSession(t, guest), "/home")
	test("owner flag without a user", testHomeSession(t, ownerWithoutUser), "/home")
	test("malformed cookie", "not-a-session", "/home")
	test("cookie signed with another key", forged, "/home")

	// RULE: A nil context reads as signed out, and never panics
	require.Equal(t, "/home", homePage(nil, &domain), "nil context")
}

// TestHomePage_StartupDomain verifies that every visitor goes to /startup until the Domain is set up
func TestHomePage_StartupDomain(t *testing.T) {

	domain := testHomeDomain()
	domain.StateID = model.DomainStateStartup

	cookies := map[string]string{
		"signed out":   "",
		"domain owner": testHomeSession(t, testHomeOwner()),
		"member":       testHomeSession(t, testHomeMember()),
	}

	for description, cookie := range cookies {
		ctx, _ := testHomeRequest(cookie)
		require.Equal(t, "/startup", homePage(ctx, &domain), description)
	}
}

// TestGetHomeDomain_Redirects verifies that the Domain branch answers with a temporary redirect to the home page
func TestGetHomeDomain_Redirects(t *testing.T) {

	// A zero Factory caches a blank Domain, which is still in STARTUP
	ctx, recorder := testHomeRequest(testHomeSession(t, testHomeOwner()))
	require.NoError(t, getHome_Domain(ctx, &service.Factory{}, unusedSession{}))

	require.Equal(t, http.StatusTemporaryRedirect, recorder.Code)
	require.Equal(t, "/startup", recorder.Header().Get("Location"))
}
