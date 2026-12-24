package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/set"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestTemplate_CalculateInheritance_Loops refuses a Template that extends itself, directly or
// through another Template, instead of recursing until the stack overflows
func TestTemplate_CalculateInheritance_Loops(t *testing.T) {

	tests := []struct {
		name    string
		extends map[string][]string
	}{
		{"extends itself", map[string][]string{"self": {"self"}}},
		{"two extend each other", map[string][]string{"ping": {"pong"}, "pong": {"ping"}}},
		{"loop further up the chain", map[string][]string{"child": {"a"}, "a": {"b"}, "b": {"a"}}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {

			service := newInheritanceTestTemplates(test.extends)

			var err error
			require.NotPanics(t, func() { err = service.calculateAllInheritance() })
			require.Error(t, err)
			require.Error(t, err)
			require.Equal(t, "Template inheritance loops back on itself", derp.RootMessage(err))
		})
	}
}

// TestTemplate_CalculateInheritance_Diamond accepts a Template reached twice by different routes,
// because that is shared ancestry, not a loop
func TestTemplate_CalculateInheritance_Diamond(t *testing.T) {

	service := newInheritanceTestTemplates(map[string][]string{
		"child": {"left", "right"},
		"left":  {"base"},
		"right": {"base"},
		"base":  {},
	})

	require.NoError(t, service.calculateAllInheritance())
}

// newInheritanceTestTemplates returns a Template service whose prep area holds one Template
// for each key, extending the Templates listed for it
func newInheritanceTestTemplates(extends map[string][]string) *Template {

	service := &Template{templatePrep: make(set.Map[model.Template])}

	for templateID, parents := range extends {
		template := model.NewTemplate(templateID, nil)
		template.Extends = parents
		service.templatePrep[templateID] = template
	}

	return service
}
