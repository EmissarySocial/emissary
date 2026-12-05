package service

import (
	"bytes"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	modelStep "github.com/EmissarySocial/emissary/model/step"
	"github.com/benpate/form"
	"github.com/benpate/form/widget"
	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
)

// passwordFormOwner stands in for the Settings builder that renders the form's options
type passwordFormOwner struct {
	hasPassword bool
}

// HasPassword returns TRUE if this User has set a password
func (owner passwordFormOwner) HasPassword() bool {
	return owner.hasPassword
}

// TestUserSettings_PasswordForm_NewUserCreatesAPassword draws the shipped form for a User with no
// password, as the welcome link does. A "Current Password" field there would block the form (BUG-006027)
func TestUserSettings_PasswordForm_NewUserCreatesAPassword(t *testing.T) {

	html := renderPasswordForm(t, false)

	require.Contains(t, html, "Create Your Password")
	require.Contains(t, html, `name="new_password"`)
	require.Contains(t, html, `name="confirm_password"`)
	require.NotContains(t, html, "Change Password")
	require.NotContains(t, html, `name="current_password"`)
}

// TestUserSettings_PasswordForm_ExistingUserConfirmsTheirPassword draws the shipped form for a
// User who has a password, which they must type before changing it
func TestUserSettings_PasswordForm_ExistingUserConfirmsTheirPassword(t *testing.T) {

	html := renderPasswordForm(t, true)

	require.Contains(t, html, "Change Password")
	require.Contains(t, html, `name="current_password"`)
	require.Contains(t, html, `name="new_password"`)
	require.NotContains(t, html, "Create Your Password")
}

// renderPasswordForm draws user-settings' password-form the way its edit step does
func renderPasswordForm(t *testing.T, hasPassword bool) string {

	t.Helper()
	widget.UseAll()

	// Find the edit step in the shipped action
	template := userSettingsTemplate(t)
	action, exists := template.Actions["password-form"]
	require.True(t, exists)

	var editStep modelStep.EditModelObject
	var found bool

	for _, step := range allSteps(action.Steps) {
		if typed, isEdit := step.(modelStep.EditModelObject); isEdit {
			editStep, found = typed, true
		}
	}

	require.True(t, found, "password-form must have an edit step")

	// Render its options for this User
	options := make([]string, 0, len(editStep.Options))

	for _, option := range editStep.Options {
		var buffer bytes.Buffer
		require.NoError(t, option.Execute(&buffer, passwordFormOwner{hasPassword: hasPassword}))
		options = append(options, buffer.String())
	}

	// Draw the form
	user := model.NewUser()
	html, err := form.Editor(schema.New(model.UserSchema()), editStep.Form, &user, nil, options...)
	require.NoError(t, err)

	return html
}
