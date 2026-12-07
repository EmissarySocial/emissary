package service

import (
	"os"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/hjson/hjson-go/v4"
	"github.com/stretchr/testify/require"
)

// TestUserOutbox_Wizard_NewUserChoosesAPassword draws the profile wizard for a User with no password,
// such as one who registered by email, so it asks them to choose one (BUG-006027)
func TestUserOutbox_Wizard_NewUserChoosesAPassword(t *testing.T) {

	html := renderEditForm(t, userOutboxTemplate(t), "wizard-1", editFormOwner{hasPassword: false})

	require.Contains(t, html, `name="displayName"`)
	require.Contains(t, html, `name="username"`)
	require.Contains(t, html, `name="emailAddress"`)
	require.Contains(t, html, `name="new_password"`)
	require.Contains(t, html, "Choose Your Password")
}

// TestUserOutbox_Wizard_ExistingUserKeepsTheirPassword draws the profile wizard for a User who has a
// password, which the wizard never asks for or replaces
func TestUserOutbox_Wizard_ExistingUserKeepsTheirPassword(t *testing.T) {

	html := renderEditForm(t, userOutboxTemplate(t), "wizard-1", editFormOwner{hasPassword: true})

	require.Contains(t, html, `name="displayName"`)
	require.Contains(t, html, `name="username"`)
	require.Contains(t, html, `name="emailAddress"`)
	require.NotContains(t, html, `name="new_password"`)
	require.NotContains(t, html, "Choose Your Password")
}

// userOutboxTemplate parses the shipped user-outbox definition
func userOutboxTemplate(t *testing.T) model.Template {

	t.Helper()

	definition, err := os.ReadFile("../_embed/templates/user-outbox/template.hjson")
	require.NoError(t, err)

	result := model.NewTemplate("user-outbox", testFuncMap())
	require.NoError(t, hjson.Unmarshal(definition, &result))

	return result
}
