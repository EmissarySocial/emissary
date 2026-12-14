package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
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
func (fake fakeRegistrationLookup) UsernameExists(_ data.Session, userID primitive.ObjectID, username string) bool {
	return (fake.username != "") && (userID != fake.userID) && strings.EqualFold(username, fake.username)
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
