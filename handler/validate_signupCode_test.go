package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// signupCodeAnswer is the JSON that the invite-code validator answers with
type signupCodeAnswer struct {
	Valid   bool   `json:"valid"`
	Message string `json:"message"`
}

// checkSignupCode asks validateSignupCode about one code, and records its response in recorder
func checkSignupCode(t *testing.T, recorder *httptest.ResponseRecorder, blocker clientBlocker, readOnlyDomain *model.Domain, query string) error {

	t.Helper()

	request := httptest.NewRequest(http.MethodGet, "/.validate/signupCode?"+query, nil)
	request.Header.Set("User-Agent", "registration-test")
	ctx := echo.New().NewContext(request, recorder)

	registrationService := service.Registration{}
	return validateSignupCode(ctx, &registrationService, blocker, readOnlyDomain)
}

// newInviteCodeDomain returns a Domain that uses the invite-code form with the provided code
func newInviteCodeDomain(registrationID string, code string) *model.Domain {
	result := model.NewDomain()
	result.RegistrationID = registrationID
	result.RegistrationData["secret"] = code
	return &result
}

// readSignupCodeAnswer decodes the JSON body of a recorded answer
func readSignupCodeAnswer(t *testing.T, recorder *httptest.ResponseRecorder) signupCodeAnswer {

	t.Helper()

	result := signupCodeAnswer{}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result), recorder.Body.String())
	return result
}

// TestValidateSignupCode_RightCode answers valid, and never counts against the client
func TestValidateSignupCode_RightCode(t *testing.T) {

	digitalDome := newTestDome()
	domain := newInviteCodeDomain("register-invite-code", "open-sesame")

	// More right answers than the Dome allows wrong ones
	for attempt := 1; attempt <= 10; attempt++ {
		recorder := httptest.NewRecorder()
		err := checkSignupCode(t, recorder, digitalDome, domain, "field=secret&value=open-sesame")
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, recorder.Code)
		require.Equal(t, signupCodeAnswer{Valid: true}, readSignupCodeAnswer(t, recorder))
	}

	require.NoError(t, digitalDome.VerifyRequest(newRegistrationRequest()))
}

// TestValidateSignupCode_WrongCodeBlocksTheClient answers each wrong code with a 403 the field can read,
// and lets the Dome block the client once it has guessed too often (BUG-006150)
func TestValidateSignupCode_WrongCodeBlocksTheClient(t *testing.T) {

	digitalDome := newTestDome()
	domain := newInviteCodeDomain("register-invite-code", "open-sesame")

	// The Dome lets the first six guesses through
	for guess := 1; guess <= 6; guess++ {

		require.NoError(t, digitalDome.VerifyRequest(newRegistrationRequest()), "guess %d", guess)

		recorder := httptest.NewRecorder()
		err := checkSignupCode(t, recorder, digitalDome, domain, "field=secret&value=wrong-guess")
		require.NoError(t, err, "guess %d", guess)
		require.Equal(t, http.StatusForbidden, recorder.Code, "guess %d", guess)
		require.Equal(t, signupCodeAnswer{Valid: false, Message: "That invite code is not correct."}, readSignupCodeAnswer(t, recorder), "guess %d", guess)
		require.NotContains(t, recorder.Body.String(), "open-sesame", "guess %d", guess)
	}

	// RULE: The seventh request from that client is blocked before it reaches the validator
	require.True(t, derp.IsForbidden(digitalDome.VerifyRequest(newRegistrationRequest())))
}

// TestValidateSignupCode_OtherForms answers 404 on a site whose registration form is not the invite-code
// form, so the webhook Shared Secret cannot be tested here
func TestValidateSignupCode_OtherForms(t *testing.T) {

	digitalDome := newTestDome()

	for _, registrationID := range []string{"register-webhook", "register-simple", ""} {

		domain := newInviteCodeDomain(registrationID, "open-sesame")

		for _, typed := range []string{"open-sesame", "wrong-guess"} {
			recorder := httptest.NewRecorder()
			err := checkSignupCode(t, recorder, digitalDome, domain, "field=secret&value="+typed)
			require.True(t, derp.IsNotFound(err), "%s %q", registrationID, typed)
			require.Empty(t, recorder.Body.String(), "%s %q", registrationID, typed)
		}
	}

	// A 404 is the error handler's to count, not this validator's
	require.NoError(t, digitalDome.VerifyRequest(newRegistrationRequest()))
}

// TestValidateSignupCode_OtherFields refuses any field but the secret, without checking a code
func TestValidateSignupCode_OtherFields(t *testing.T) {

	digitalDome := newTestDome()
	domain := newInviteCodeDomain("register-invite-code", "open-sesame")

	for _, query := range []string{"", "value=open-sesame", "field=username&value=open-sesame", "field=SECRET&value=open-sesame"} {
		recorder := httptest.NewRecorder()
		err := checkSignupCode(t, recorder, digitalDome, domain, query)
		require.NoError(t, err, query)
		require.Equal(t, http.StatusBadRequest, recorder.Code, query)
		require.Equal(t, signupCodeAnswer{Valid: false, Message: "Invalid field"}, readSignupCodeAnswer(t, recorder), query)
	}
}
