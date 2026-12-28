package step

import (
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
)

// FramePolicyAll is the `allow` value that lets any website show the page in a frame
const FramePolicyAll = "all"

// SetFramePolicy is a Step that chooses which websites may show the page in a frame
type SetFramePolicy struct {
	Allow string
}

// NewSetFramePolicy returns a fully initialized SetFramePolicy object
func NewSetFramePolicy(stepInfo mapof.Any) (SetFramePolicy, error) {

	allow := stepInfo.GetString("allow")

	// RULE: Only "all" is defined, so a Template cannot depend on an undesigned value
	if allow != FramePolicyAll {
		return SetFramePolicy{}, derp.BadRequest("model.step.NewSetFramePolicy", "Step 'set-frame-policy' requires 'allow: all'", allow)
	}

	return SetFramePolicy{
		Allow: allow,
	}, nil
}

// Name returns the name of the step, which is used in debugging.
func (step SetFramePolicy) Name() string {
	return "set-frame-policy"
}

// RequiredModel returns the name of the model object that MUST be present in the Template.
// If this value is not empty, then the Template MUST use this model object.
func (step SetFramePolicy) RequiredModel() string {
	return ""
}

// RequiredStates returns a slice of states that must be defined any Template that uses this Step
func (step SetFramePolicy) RequiredStates() []string {
	return []string{}
}

// RequiredRoles returns a slice of roles that must be defined any Template that uses this Step
func (step SetFramePolicy) RequiredRoles() []string {
	return []string{}
}
