package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestTemplate_CanBeContainedBy_Nil refuses every container for a nil Template, instead of panicking
func TestTemplate_CanBeContainedBy_Nil(t *testing.T) {

	var template *Template

	require.NotPanics(t, func() {
		require.False(t, template.CanBeContainedBy("top", "outbox"))
	})
}

// TestTemplate_CanBeContainedBy accepts only the container roles that the Template lists
func TestTemplate_CanBeContainedBy(t *testing.T) {

	template := NewTemplate("article", nil)
	template.ContainedBy = []string{"outbox", "folder"}

	require.True(t, template.CanBeContainedBy("folder"))
	require.True(t, template.CanBeContainedBy("top", "outbox"))
	require.False(t, template.CanBeContainedBy("top"))
	require.False(t, template.CanBeContainedBy())
}

// TestTemplate_IsValidRole_Nil refuses every role for a nil Template, instead of panicking
func TestTemplate_IsValidRole_Nil(t *testing.T) {

	var template *Template

	require.NotPanics(t, func() {
		require.False(t, template.IsValidRole(MagicRoleOwner))
		require.False(t, template.IsValidRole("editor"))
	})
}

// TestTemplate_IsValidRole accepts the magic roles and the custom roles that the Template defines
func TestTemplate_IsValidRole(t *testing.T) {

	template := NewTemplate("article", nil)
	template.AccessRoles["editor"] = Role{}

	require.True(t, template.IsValidRole(MagicRoleAnonymous))
	require.True(t, template.IsValidRole("editor"))
	require.False(t, template.IsValidRole("publisher"))
}
