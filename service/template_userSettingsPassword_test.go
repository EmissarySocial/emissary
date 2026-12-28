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

// editFormOwner stands in for the builder that renders an edit step's options
type editFormOwner struct {
	hasPassword bool
}

// HasPassword returns TRUE if this User has set a password
func (owner editFormOwner) HasPassword() bool {
	return owner.hasPassword
}

// UserID returns a fixed User ID for the step's endpoint option
func (owner editFormOwner) UserID() string {
	return "000000000000000000000001"
}

// TestUserSettings_PasswordForm_NewUserCreatesAPassword draws the shipped form for a User with no
// password, such as one who registered by email. A "Current Password" field would block it (BUG-006027)
func TestUserSettings_PasswordForm_NewUserCreatesAPassword(t *testing.T) {

	html := renderEditForm(t, userSettingsTemplate(t), "password-form", editFormOwner{hasPassword: false})

	require.Contains(t, html, "Create Your Password")
	require.Contains(t, html, `name="new_password"`)
	require.Contains(t, html, `name="confirm_password"`)
	require.NotContains(t, html, "Change Password")
	require.NotContains(t, html, `name="current_password"`)
}

// TestUserSettings_PasswordForm_ExistingUserConfirmsTheirPassword draws the shipped form for a
// User who has a password, which they must type before changing it
func TestUserSettings_PasswordForm_ExistingUserConfirmsTheirPassword(t *testing.T) {

	html := renderEditForm(t, userSettingsTemplate(t), "password-form", editFormOwner{hasPassword: true})

	require.Contains(t, html, "Change Password")
	require.Contains(t, html, `name="current_password"`)
	require.Contains(t, html, `name="new_password"`)
	require.NotContains(t, html, "Create Your Password")
}

// renderEditForm draws the edit step of a shipped action the way that step does, for a User
func renderEditForm(t *testing.T, template model.Template, actionID string, owner editFormOwner) string {

	t.Helper()
	widget.UseAll()

	// Find the edit step in the shipped action
	action, exists := template.Actions[actionID]
	require.True(t, exists, actionID)

	var editStep modelStep.EditModelObject
	var found bool

	for _, step := range allSteps(action.Steps) {
		if typed, isEdit := step.(modelStep.EditModelObject); isEdit {
			editStep, found = typed, true
		}
	}

	require.True(t, found, "%s must have an edit step", actionID)

	// Render its options for this User
	options := make([]string, 0, len(editStep.Options))

	for _, option := range editStep.Options {
		var buffer bytes.Buffer
		require.NoError(t, option.Execute(&buffer, owner))
		options = append(options, buffer.String())
	}

	// Draw the form
	user := model.NewUser()
	html, err := form.Editor(schema.New(model.UserSchema()), editStep.Form, &user, nil, options...)
	require.NoError(t, err)

	return html
}
