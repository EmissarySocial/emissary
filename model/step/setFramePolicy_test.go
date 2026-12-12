package step

import (
	"testing"

	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestSetFramePolicy verifies that a "set-frame-policy" step parses its configuration
func TestSetFramePolicy(t *testing.T) {

	step, err := NewSetFramePolicy(mapof.Any{"allow": "all"})
	require.NoError(t, err)
	require.Equal(t, FramePolicyAll, step.Allow)

	require.Equal(t, "set-frame-policy", step.Name())
	require.Equal(t, "", step.RequiredModel())
	require.Equal(t, []string{}, step.RequiredStates())
	require.Equal(t, []string{}, step.RequiredRoles())
}

// TestSetFramePolicy_RefusesUndefinedValues verifies that only "all" is accepted
func TestSetFramePolicy_RefusesUndefinedValues(t *testing.T) {

	cases := []mapof.Any{
		{},
		{"allow": ""},
		{"allow": "ALL"},
		{"allow": "self"},
		{"allow": "*"},
		{"allow": "https://emissary.social"},
	}

	for _, stepInfo := range cases {
		_, err := NewSetFramePolicy(stepInfo)
		require.Error(t, err, stepInfo)
	}
}
