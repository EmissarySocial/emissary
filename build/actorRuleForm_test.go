package build

import (
	"net/url"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/form"
	"github.com/benpate/form/widget"
	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
)

// TestActorRuleForm_AllowClearsTheAction posts the Allow button of the user-settings
// "actor-rule" form over an existing MUTE rule.  The action must come back empty, because that
// is what sends the pipeline to its delete branch.
func TestActorRuleForm_AllowClearsTheAction(t *testing.T) {

	widget.UseAll()

	// The action buttons of _embed/templates/user-settings/template.hjson
	element := form.Element{
		Type: "layout-vertical",
		Children: []form.Element{
			{Type: "radio-button-group-horizontal", Path: "action", Options: map[string]any{"provider": "actor-rule-buttons"}},
		},
	}

	editForm := form.New(schema.New(model.RuleSchema()), element)

	for _, action := range []string{model.RuleActionMute, model.RuleActionBlock, model.RuleActionLabel} {

		rule := model.NewRule()
		rule.Action = action

		require.NoError(t, editForm.SetURLValues(&rule, url.Values{"action": []string{""}}, nil))
		require.Empty(t, rule.Action, action)
	}
}
