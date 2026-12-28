package step

import (
	"testing"

	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestEditModelObject verifies that an "edit" step parses its configuration
func TestEditModelObject(t *testing.T) {

	step, err := NewEditModelObject(mapof.Any{
		"form":    map[string]any{"type": "layout-vertical"},
		"options": []string{"delete", "{{.Token}}"},
	}, nil)
	require.Nil(t, err)
	require.Equal(t, step.Form, step.GetForm())
	require.Len(t, step.Options, 2)

	require.Equal(t, "edit", step.Name())
	require.Equal(t, "", step.RequiredModel())
	require.Equal(t, []string{}, step.RequiredStates())
	require.Equal(t, []string{}, step.RequiredRoles())
}

// TestEditModelObject_RequiresForm verifies that a step with no form, or an empty one, fails at load
func TestEditModelObject_RequiresForm(t *testing.T) {

	_, err := NewEditModelObject(mapof.Any{}, nil)
	require.Error(t, err)

	_, err = NewEditModelObject(mapof.Any{"form": map[string]any{}}, nil)
	require.Error(t, err)
}

// TestEditModelObject_ThemeForm verifies that "theme-form" stands in for a form, on Domain Templates only
func TestEditModelObject_ThemeForm(t *testing.T) {

	step, err := NewEditModelObject(mapof.Any{"theme-form": true}, nil)
	require.NoError(t, err)
	require.True(t, step.ThemeForm)
	require.Equal(t, "Domain", step.RequiredModel())
}

// TestEditModelObject_FormAndThemeForm verifies that a step may not name both a form and the Theme's form
func TestEditModelObject_FormAndThemeForm(t *testing.T) {

	_, err := NewEditModelObject(mapof.Any{
		"form":       map[string]any{"type": "layout-vertical"},
		"theme-form": true,
	}, nil)
	require.Error(t, err)
}

// TestEditModelObject_InvalidForm verifies that an invalid form is rejected
func TestEditModelObject_InvalidForm(t *testing.T) {
	_, err := NewEditModelObject(mapof.Any{"form": "not-valid-json"}, nil)
	require.NotNil(t, err)
}

// TestEditModelObject_InvalidOption verifies that an invalid option is rejected
func TestEditModelObject_InvalidOption(t *testing.T) {
	_, err := NewEditModelObject(mapof.Any{
		"form":    map[string]any{"type": "layout-vertical"},
		"options": []string{"{{ .Unclosed"},
	}, nil)
	require.NotNil(t, err)
}

// TestEditModelObject_OptionsUseFuncMap verifies that "edit" options are parsed with the
// helper functions passed in, so an option may call iif (BUG-268)
func TestEditModelObject_OptionsUseFuncMap(t *testing.T) {

	stepInfo := mapof.Any{
		"form":    map[string]any{"type": "layout-vertical"},
		"options": []string{"submit-label:{{iif .IsNew `Add a Note` `Update Note`}}"},
	}

	_, err := NewEditModelObject(stepInfo, testFuncMap())
	require.NoError(t, err)

	// Without the helper functions, the same option cannot parse
	_, err = NewEditModelObject(stepInfo, nil)
	require.Error(t, err)
}
