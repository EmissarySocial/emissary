package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestLookupProvider_RuleActions confirms that every rule editor offers Label, Mute, and Block, each with an icon and a description
func TestLookupProvider_RuleActions(t *testing.T) {

	for name := range ruleActionGroups {

		codes := LookupProvider{}.Group(name).Get()
		require.Len(t, codes, 3, name)

		for index, value := range []string{model.RuleActionLabel, model.RuleActionMute, model.RuleActionBlock} {
			require.Equal(t, value, codes[index].Value, name)
			require.NotEmpty(t, codes[index].Icon, name)
			require.NotEmpty(t, codes[index].Description, name)
		}
	}
}

// TestLookupProvider_RuleActions_AudienceWording confirms that a server-wide rule is never described in a single User's words
func TestLookupProvider_RuleActions_AudienceWording(t *testing.T) {

	for _, ruleType := range []string{model.RuleTypeActor, model.RuleTypeDomain, model.RuleTypeTag} {

		mine := ruleActionCodes(ruleType, false)
		everyone := ruleActionCodes(ruleType, true)

		for index := range mine {
			require.NotEqual(t, mine[index].Description, everyone[index].Description, ruleType+" "+mine[index].Value)
			require.NotContains(t, everyone[index].Description, "your newsfeed", ruleType+" "+everyone[index].Value)
		}
	}
}

// TestLookupProvider_ActorRuleButtons confirms that the quick editor offers Allow first, then a User's person-rule actions
func TestLookupProvider_ActorRuleButtons(t *testing.T) {

	codes := LookupProvider{}.Group("actor-rule-buttons").Get()
	require.Len(t, codes, 4)
	require.Empty(t, codes[0].Value)
	require.Equal(t, "Allow", codes[0].Label)
	require.Equal(t, ruleActionCodes(model.RuleTypeActor, false), codes[1:])
}

// TestLookupProvider_RuleActions_UnknownTypeIsEmpty confirms that an unknown rule type gets blank descriptions, not a panic
func TestLookupProvider_RuleActions_UnknownTypeIsEmpty(t *testing.T) {

	codes := ruleActionCodes("UNKNOWN", false)
	require.Len(t, codes, 3)
	require.Empty(t, codes[0].Description)
}
