package tests

import (
	"bytes"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/model/step"
	"github.com/stretchr/testify/require"
)

// TestCreate_OpenRolesRefuseSavedStreams verifies that a create action open to visitors or to every
// signed-in person refuses a Stream that is already saved
func TestCreate_OpenRolesRefuseSavedStreams(t *testing.T) {

	for _, group := range templateGroups {
		t.Run(group.Name, func(t *testing.T) {

			loaded := loadGroup(t, group)
			checked := 0

			for _, templateID := range loaded.templateIDs() {

				template, err := loaded.Templates.Load(templateID)
				require.NoError(t, err)

				action, exists := template.Actions["create"]

				if !exists || !isOpenToStrangers(action) {
					continue
				}

				checked++

				// RULE: The guard comes first, so that no other step can write before it runs
				require.NotEmpty(t, action.Steps, templateID)
				guard, isRequire := action.Steps[0].(step.Require)
				require.True(t, isRequire, "%s: anyone can open /<streamId>/create on a saved Stream, so its first step must be {do:\"require\", condition:\"{{.IsNew}}\"}", templateID)
				require.True(t, guardAllows(t, guard, true), "%s: a new Stream must pass", templateID)
				require.False(t, guardAllows(t, guard, false), "%s: a saved Stream must be refused", templateID)
			}

			// Emissary's reply, share, and waitlist entry load with every group
			require.GreaterOrEqual(t, checked, 3, "this test is watching too few templates")
		})
	}
}

// isOpenToStrangers returns TRUE if an Action is open to people with no tie to the Stream
func isOpenToStrangers(action model.Action) bool {

	open := func(roles []string) bool {
		for _, role := range roles {
			if role == model.MagicRoleAnonymous || role == model.MagicRoleAuthenticated {
				return true
			}
		}
		return false
	}

	if open(action.Roles) {
		return true
	}

	for _, roles := range action.StateRoles {
		if open(roles) {
			return true
		}
	}

	return false
}

// guardAllows evaluates a require step's condition against a Stream that is, or is not, new
func guardAllows(t *testing.T, guard step.Require, isNew bool) bool {

	t.Helper()

	var buffer bytes.Buffer
	require.NoError(t, guard.Condition.Execute(&buffer, struct{ IsNew bool }{IsNew: isNew}))
	return buffer.String() == "true"
}
