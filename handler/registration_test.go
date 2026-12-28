package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/digital-dome/dome"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// fakeRegistrationLookup answers registrationRefusedPage from one stored User
type fakeRegistrationLookup struct {
	userID   primitive.ObjectID
	username string
}

// LoadByID finds the stored User by its ID
func (fake fakeRegistrationLookup) LoadByID(_ data.Session, userID primitive.ObjectID, result *model.User) error {

	if fake.userID.IsZero() || (userID != fake.userID) {
		return derp.NotFound("fakeRegistrationLookup.LoadByID", "User not found")
	}

	result.UserID = fake.userID
	result.Username = fake.username
	return nil
}

// UsernameExists finds the stored User by its username, in any letter case
func (fake fakeRegistrationLookup) UsernameExists(_ data.Session, userID primitive.ObjectID, username string) (bool, error) {
	return (fake.username != "") && (userID != fake.userID) && strings.EqualFold(username, fake.username), nil
}

// TestRegistrationRefusedPage pins which page explains each refused welcome link (BUG-006106)
func TestRegistrationRefusedPage(t *testing.T) {

	firstID := primitive.NewObjectID()
	secondID := primitive.NewObjectID()

	// The first visitor's account already exists as mihnea_23
	lookup := fakeRegistrationLookup{userID: firstID, username: "mihnea_23"}

	tests := []struct {
		name      string
		txn       model.RegistrationTxn
		otherwise string
		expected  string
	}{
		{
			name:     "second link for a taken username",
			txn:      model.RegistrationTxn{UserID: secondID.Hex(), Username: "mihnea_23"},
			expected: "register-complete-taken",
		},
		{
			name:     "username taken in another letter case",
			txn:      model.RegistrationTxn{UserID: secondID.Hex(), Username: "Mihnea_23"},
			expected: "register-complete-taken",
		},
		{
			name:     "first link opened again",
			txn:      model.RegistrationTxn{UserID: firstID.Hex(), Username: "mihnea_23"},
			expected: "register-complete-used",
		},
		{
			name:      "nothing stands in the way, so the caller decides",
			txn:       model.RegistrationTxn{UserID: secondID.Hex(), Username: "someone_else"},
			otherwise: "register-complete-invalid",
			expected:  "register-complete-invalid",
		},
		{
			name:     "a failed save that is neither case is not explained",
			txn:      model.RegistrationTxn{UserID: secondID.Hex(), Username: "someone_else"},
			expected: "",
		},
		{
			name:      "malformed UserID and empty username",
			txn:       model.RegistrationTxn{UserID: "not-an-id"},
			otherwise: "register-complete-invalid",
			expected:  "register-complete-invalid",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual := registrationRefusedPage(nil, lookup, test.txn, test.otherwise)
			require.Equal(t, test.expected, actual)
		})
	}
}

// TestWelcomeEmailFailed pins the message a visitor sees when the welcome email cannot be sent (BUG-006143)
func TestWelcomeEmailFailed(t *testing.T) {

	// Simulate the form's htmx post
	request := httptest.NewRequest(http.MethodPost, "/register", nil)
	recorder := httptest.NewRecorder()
	ctx := echo.New().NewContext(request, recorder)

	// The send fails because the Domain has no SMTP connection
	sendError := derp.Internal("TestWelcomeEmailFailed", "Cannot send email because SMTP is not configured for this domain", "user-welcome")
	require.NoError(t, welcomeEmailFailed(ctx, sendError))

	// A 200 that htmx swaps into the form's message area
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "#htmx-response-message", recorder.Header().Get("Hx-Retarget"))
	require.Equal(t, "innerHTML", recorder.Header().Get("Hx-Reswap"))

	// The visitor sees fixed text, and nothing from the send error
	body := recorder.Body.String()
	require.Contains(t, body, welcomeEmailFailedMessage)
	require.Contains(t, body, `class="text-red"`)
	require.NotContains(t, body, "SMTP")
}

// newRegistrationRequest returns the form's htmx post from one fixed visitor
func newRegistrationRequest() *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/register", nil)
	request.Header.Set("User-Agent", "registration-test")
	return request
}

// newTestDome returns a Digital Dome that sees every request as coming from one IP address
func newTestDome() *dome.Dome {
	return dome.New(func(*http.Request) string { return "198.51.100.7" })
}

// TestRegistrationRefused_WrongSecretBlocksTheClient shows each wrong invite code in the form, and
// lets the Dome block the client once it has guessed too often (BUG-006150)
func TestRegistrationRefused_WrongSecretBlocksTheClient(t *testing.T) {

	digitalDome := newTestDome()
	wrongSecret := derp.Wrap(derp.Forbidden("service.Registration.Validate", "That invite code is not correct."), "handler.PostRegister", "Validating registration")

	// The Dome lets the first six guesses through, and each one is shown in the form
	for guess := 1; guess <= 6; guess++ {

		require.NoError(t, digitalDome.VerifyRequest(newRegistrationRequest()), "guess %d", guess)

		recorder := httptest.NewRecorder()
		ctx := echo.New().NewContext(newRegistrationRequest(), recorder)
		require.NoError(t, registrationRefused(ctx, digitalDome, wrongSecret), "guess %d", guess)

		require.Equal(t, http.StatusOK, recorder.Code, "guess %d", guess)
		require.Equal(t, "#htmx-response-message", recorder.Header().Get("Hx-Retarget"), "guess %d", guess)
		require.Contains(t, recorder.Body.String(), "That invite code is not correct.", "guess %d", guess)
	}

	// RULE: The seventh request from that client is blocked before it reaches the form
	err := digitalDome.VerifyRequest(newRegistrationRequest())
	require.Error(t, err)
	require.True(t, derp.IsForbidden(err))
}

// TestRegistrationRefused_OtherRefusalsDoNotBlock shows any other refusal in the form, without
// counting it against the client
func TestRegistrationRefused_OtherRefusalsDoNotBlock(t *testing.T) {

	digitalDome := newTestDome()
	untickedTerms := derp.BadRequest("service.Registration.Validate", "Please accept the Terms of Service to register.")

	// Many more refusals than the Dome allows guesses
	for attempt := 1; attempt <= 20; attempt++ {

		recorder := httptest.NewRecorder()
		ctx := echo.New().NewContext(newRegistrationRequest(), recorder)
		require.NoError(t, registrationRefused(ctx, digitalDome, untickedTerms), "attempt %d", attempt)

		require.Equal(t, http.StatusOK, recorder.Code, "attempt %d", attempt)
		require.Contains(t, recorder.Body.String(), "Please accept the Terms of Service to register.", "attempt %d", attempt)
	}

	// The client is still welcome
	require.NoError(t, digitalDome.VerifyRequest(newRegistrationRequest()))
}
